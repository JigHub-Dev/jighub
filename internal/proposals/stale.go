package proposals

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// Propuestas sin movimiento: a los StaleDays sin actividad (comentarios o versiones) se avisa a la autora; si pasan otros
// StaleCloseDays sin que pase nada, se cierra sola con reason `stale`. Se ejecuta de forma perezosa (al abrir la lista de
// propuestas, `SweepStale`) y a mano con `CloseStale`; no hay tarea en segundo plano. Reabrirla borra el aviso y reinicia el plazo.

// Valores por defecto de un proyecto sin ajustes propios.
const (
	DefaultStaleDays      = issues.ProposalStaleDays // la cola de agentes usa el mismo plazo
	DefaultStaleCloseDays = 14
)

// StaleSettings es el plazo de un proyecto.
type StaleSettings struct {
	Enabled   bool
	Days      int // días sin actividad antes del aviso (7 a 365)
	CloseDays int // días más, tras el aviso, antes de cerrar (1 a 365)
}

// StaleSettings lee el plazo del proyecto (el de por defecto si no tiene fila).
func (s *Service) StaleSettings(ctx context.Context, p store.Project) (StaleSettings, error) {
	r, err := s.q.GetProposalSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return StaleSettings{Enabled: true, Days: DefaultStaleDays, CloseDays: DefaultStaleCloseDays}, nil
	}
	if err != nil {
		return StaleSettings{}, err
	}
	return StaleSettings{Enabled: r.StaleEnabled, Days: int(r.StaleDays), CloseDays: int(r.StaleCloseDays)}, nil
}

// SaveStaleSettings guarda el plazo del proyecto.
func (s *Service) SaveStaleSettings(ctx context.Context, p store.Project, st StaleSettings) error {
	return saveStale(ctx, s.q, p, st)
}

func saveStale(ctx context.Context, q store.Querier, p store.Project, st StaleSettings) error {
	if st.Days < 7 || st.Days > 365 {
		return campoerr.Con(diTexto(textos.RevisionTroncoAvisoSinMovimientoRango), campoerr.Dato{Field: "stale_days", Min: 7, Max: 365})
	}
	if st.CloseDays < 1 || st.CloseDays > 365 {
		return campoerr.Con(diTexto(textos.RevisionTroncoCierreTrasAvisoRango), campoerr.Dato{Field: "stale_close_days", Min: 1, Max: 365})
	}
	return q.UpsertProposalSettings(ctx, store.UpsertProposalSettingsParams{ProjectID: p.ID, StaleEnabled: st.Enabled, StaleDays: int32(st.Days), StaleCloseDays: int32(st.CloseDays)})
}

const day = 24 * time.Hour

// CloseStale avisa y cierra las propuestas abiertas del proyecto sin movimiento. Devuelve cuántas avisó y cuántas cerró.
// Una propuesta con actividad después del aviso (comentario o versión) no se cierra: se vuelve a avisar si vuelve a quedar quieta.
// Un proyecto archivado es de solo lectura: ni se avisa ni se cierra.
func (s *Service) CloseStale(ctx context.Context, p store.Project) (warned, closed int, err error) {
	if p.ArchivedAt.Valid {
		return 0, 0, nil
	}
	st, err := s.StaleSettings(ctx, p)
	if err != nil || !st.Enabled {
		return 0, 0, err
	}
	rows, err := s.q.ListOpenProposalActivity(ctx, p.ID)
	if err != nil {
		return 0, 0, err
	}
	now := s.now()
	for _, r := range rows {
		last := r.LastActivity.Time
		if r.StaleNoticedAt.Valid && !r.StaleNoticedAt.Time.Before(last) {
			// Avisada y nadie ha hecho nada desde entonces.
			if now.Sub(r.StaleNoticedAt.Time) >= time.Duration(st.CloseDays)*day {
				if s.closeStale(ctx, p, propOf(r), r.StaleNoticedAt.Time, st) {
					closed++
				}
			}
			continue
		}
		if now.Sub(last) >= time.Duration(st.Days)*day {
			if s.warnStale(ctx, p, propOf(r), now, last, st) {
				warned++
			}
		}
	}
	return warned, closed, nil
}

func (s *Service) warnStale(ctx context.Context, p store.Project, row store.Proposal, now, last time.Time, st StaleSettings) bool {
	if err := s.q.SetProposalStaleNoticed(ctx, store.SetProposalStaleNoticedParams{ProjectID: p.ID, Number: row.Number, StaleNoticedAt: tstz(now)}); err != nil {
		return false
	}
	idle := int(now.Sub(last) / day)
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), int(row.Number)), systemActor, "proposal_stale", map[string]any{"idle_days": idle, "close_in_days": st.CloseDays})
	if s.hub != nil {
		if t, ok := recipientOf(row); ok {
			theirs := s.languageOf(ctx, t)
			s.publish(ctx, nil, notify.Event{
				Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: "jighub", Subject: subjectOf(row.Number),
				Title: textos.RevisionTroncoSinMovimientoTitulo.T(theirs, idle, row.Number, row.Title),
				Body:  textos.RevisionTroncoSinMovimientoCuerpo.T(theirs, st.CloseDays),
				Href:  s.Href(ctx, p, int(row.Number)), Key: fmt.Sprintf("propuesta:%s:%d:sin-movimiento:%d", p.ID, row.Number, now.Unix()),
				Data: map[string]any{"number": row.Number},
			})
		}
	}
	return true
}

func (s *Service) closeStale(ctx context.Context, p store.Project, row store.Proposal, noticed time.Time, st StaleSettings) bool {
	ctx = authz.AsSystem(ctx) // cerrar por inactividad es regla de jighub, no lo pide quien abre la página
	by, reason := "jighub", "stale"
	// Como en Close: nunca mientras se une. Si está ocupada, queda para el siguiente repaso.
	ver := s.versionLock(row.ID)
	if !ver.TryLock() {
		return false
	}
	r, err := s.q.CloseProposal(ctx, store.CloseProposalParams{ProjectID: p.ID, Number: row.Number, ClosedBy: &by, CloseReason: &reason})
	ver.Unlock()
	if err != nil {
		return false // otra petición la cerró, la unió o la tocó a la vez
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), int(row.Number)), systemActor, "proposal_closed", map[string]any{"reason": reason, "idle_days": st.Days + st.CloseDays})
	s.autoOff(ctx, p, row.ID, "se cerró por falta de movimiento", nil) // idioma: no (queda anotado en la historia de la propuesta)
	// El único cierre por inactividad es este (30+14 días); el tronco se crea con `keep`. Nadie lo pidió (el repaso corre al abrir
	// la lista), así que no lo firma ni quien mira ni quien propuso.
	if name, ok := s.retireTrunkOf(ctx, r.ID, "stale"); ok {
		s.closeByJighub(ctx, p, jigd.TrunkCloseInput{Name: name, Reason: "stale"})
	}
	var told []uuid.UUID
	if s.hub != nil {
		if t, ok := recipientOf(r); ok && !s.muted(ctx, p, int(r.Number), t) {
			told = []uuid.UUID{t}
			theirs := s.languageOf(ctx, t)
			s.publish(ctx, nil, notify.Event{
				Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: "jighub", Subject: subjectOf(r.Number),
				Title: textos.RevisionTroncoCerradaSinMovimientoTitulo.T(theirs, r.Number, r.Title),
				Body:  textos.RevisionTroncoCerradaSinMovimientoCuerpo.T(theirs), Href: s.Href(ctx, p, int(r.Number)),
				Key:  fmt.Sprintf("propuesta:%s:%d:cerrada-stale:%d", p.ID, r.Number, noticed.Unix()),
				Data: map[string]any{"number": r.Number},
			})
		}
	}
	s.tellFollowers(ctx, p, int(r.Number), systemActor, FollowClosed, told...)
	return true
}

var systemActor = conv.Actor{Kind: "system", Name: "jighub"}

// languageOf es ctx con el idioma de quien recibe el aviso.
func (s *Service) languageOf(ctx context.Context, user uuid.UUID) context.Context {
	u, _ := s.q.GetUser(ctx, user) // sin la cuenta, el idioma por omisión
	return idioma.Con(ctx, u.Language)
}

// sweepEvery es cada cuánto, como máximo, una instalación repasa las propuestas de un mismo proyecto al abrir su lista.
const sweepEvery = 10 * time.Minute

var sweeps sync.Map // uuid del proyecto -> time.Time del último repaso

// SweepStale es CloseStale para llamarlo al abrir la lista de propuestas: repasa un proyecto como mucho cada diez minutos
// y no devuelve errores (un fallo aquí no debe romper la página).
func (s *Service) SweepStale(ctx context.Context, p store.Project) {
	ctx = tapado.ComoSistema(ctx) // lo que se guarda es de todos; se tapa al enseñarlo
	now := s.now()
	if last, ok := sweeps.Load(p.ID); ok && now.Sub(last.(time.Time)) < sweepEvery {
		return
	}
	sweeps.Store(p.ID, now)
	_, _, _ = s.CloseStale(ctx, p)
}

func tstz(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// propOf deja de la fila de actividad lo que necesitan los avisos.
func propOf(r store.ListOpenProposalActivityRow) store.Proposal {
	return store.Proposal{ID: r.ID, ProjectID: r.ProjectID, Number: r.Number, Title: r.Title, AuthorID: r.AuthorID, AuthorName: r.AuthorName, ResponsibleID: r.ResponsibleID}
}
