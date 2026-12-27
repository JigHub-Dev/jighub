package issues

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Cortacircuitos de la cola (docs/diseno/CORTACIRCUITOS.md): si quien mantiene lo enciende, la cola de un proyecto deja de dar
// tareas nuevas a un agente al que le revirtieron N cambios en M horas, hasta que una persona lo vuelve a habilitar. No le
// quita lo tomado, no frena sus cambios ni sus propuestas y no toca jig. Cuentan las reversiones del verificador (pruebas en
// rojo) y las hechas por personas; nunca las de otro agente ni las suyas. Los permisos los deciden la web y la API.

const (
	BreakerMaxReverts = 50
	BreakerMaxHours   = 168
	// BreakerSuggestedReverts y BreakerSuggestedHours son lo que se ofrece al encenderlo; de fábrica está apagado.
	BreakerSuggestedReverts = 3
	BreakerSuggestedHours   = 8

	breakerSubject = "cortacircuitos"
	verifierName   = "jigd"
)

var ErrBreakerValues = idioma.NuevoError(textos.IssuesECortacircuitos)

// Breaker es el ajuste de un proyecto; Reverts 0 es apagado.
type Breaker struct{ Reverts, Hours int }

// On dice si está encendido.
func (b Breaker) On() bool { return b.Reverts > 0 }

// BreakerStop es un agente al que la cola dejó de dar tareas.
type BreakerStop struct {
	Agent   string
	Account *uuid.UUID // su cuenta, si la tiene
	Txs     []uint64   // los cambios revertidos que lo hicieron saltar
	Hours   int
	At      time.Time
}

// Changes es «3 cambios revertidos en 8 h (@4, @6, @9)».
func (x BreakerStop) Changes() string { return x.ChangesIn(textos.IssuesEEspanol()) }

// ChangesIn es Changes en el idioma de ctx.
func (x BreakerStop) ChangesIn(ctx context.Context) string {
	refs := make([]string, len(x.Txs))
	for k, tx := range x.Txs {
		refs[k] = "@" + strconv.FormatUint(tx, 10)
	}
	t := textos.IssuesERevertidos
	if len(x.Txs) == 1 {
		t = textos.IssuesERevertidoUno
	}
	return t.T(ctx, len(x.Txs), x.Hours, strings.Join(refs, ", "))
}

// BreakerStopped es el rechazo de Take; su texto es lo que se le dice al agente.
type BreakerStopped struct{ BreakerStop }

func (e *BreakerStopped) Error() string {
	return "La cola de este proyecto no te da tareas nuevas: tienes " + e.Changes() +
		", por pruebas en rojo o a mano de una persona. Solo una persona que mantiene el proyecto te vuelve a habilitar; no insistas. " +
		"Lo que tienes tomado sigue siendo tuyo: termínalo o suéltalo, y avisa a tu responsable."
}

func breakerStopOf(r store.QueueBreakerStop) BreakerStop {
	txs := make([]uint64, len(r.Txs))
	for k, tx := range r.Txs {
		txs[k] = uint64(tx)
	}
	return BreakerStop{Agent: r.Agent, Account: r.AgentUser, Txs: txs, Hours: int(r.Hours), At: r.StoppedAt.Time}
}

// Breaker lee el ajuste del proyecto.
func (s *Service) Breaker(ctx context.Context, p conv.Project) (Breaker, error) {
	row, err := s.q.BreakerSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Breaker{}, nil
	}
	if err != nil {
		return Breaker{}, err
	}
	return Breaker{Reverts: int(row.Reverts), Hours: int(row.Hours)}, nil
}

// SetBreaker lo enciende, lo cambia o, con Reverts 0, lo apaga; apagarlo vuelve a habilitar a todos.
func (s *Service) SetBreaker(ctx context.Context, p conv.Project, by uuid.UUID, in Breaker) error {
	if in.Reverts == 0 {
		err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
			if err := q.BreakerSettingsOff(ctx, p.ID); err != nil {
				return err
			}
			return q.BreakerStopLiftAll(ctx, store.BreakerStopLiftAllParams{ProjectID: p.ID, LiftedAt: queueTime(s.Now()), LiftedBy: by})
		})
		if err == nil {
			s.breakerNoticesDone(ctx, p)
		}
		return err
	}
	if in.Reverts < 0 || in.Reverts > BreakerMaxReverts || in.Hours < 1 || in.Hours > BreakerMaxHours {
		return ErrBreakerValues
	}
	return s.q.BreakerSettingsSet(ctx, store.BreakerSettingsSetParams{ProjectID: p.ID, Reverts: int32(in.Reverts), Hours: int32(in.Hours), UpdatedBy: &by})
}

// BreakerStops son los agentes frenados ahora en el proyecto.
func (s *Service) BreakerStops(ctx context.Context, p conv.Project) ([]BreakerStop, error) {
	rows, err := s.q.BreakerStopsOpen(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]BreakerStop, len(rows))
	for k, r := range rows {
		out[k] = breakerStopOf(r)
	}
	return out, nil
}

// LiftBreaker vuelve a habilitar a un agente. Lo revertido hasta ahora deja de contar. changed es falso si no estaba frenado.
func (s *Service) LiftBreaker(ctx context.Context, p conv.Project, agent string, by uuid.UUID) (changed bool, err error) {
	agent = strings.TrimPrefix(strings.TrimSpace(agent), "@")
	n, err := s.q.BreakerStopLift(ctx, store.BreakerStopLiftParams{ProjectID: p.ID, Agent: agent, LiftedAt: queueTime(s.Now()), LiftedBy: by})
	if err != nil || n == 0 {
		return false, err
	}
	if open, err := s.q.BreakerStopsOpen(ctx, p.ID); err == nil && len(open) == 0 {
		s.breakerNoticesDone(ctx, p)
	}
	return true, nil
}

// breakerCheck es lo que mira Take: *BreakerStopped si no se le debe dar nada. Si no se puede leer el freno o el ajuste, falla
// la toma y se reintenta. Si no se puede confirmar quién revirtió, no se frena a nadie: se mirará la próxima vez.
func (s *Service) breakerCheck(ctx context.Context, p conv.Project, t Taker) error {
	open, err := s.q.BreakerStopFor(ctx, store.BreakerStopForParams{ProjectID: p.ID, Agent: t.Agent, AgentUser: t.Assignee})
	if err == nil {
		return &BreakerStopped{breakerStopOf(open)}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	set, err := s.Breaker(ctx, p)
	if err != nil || !set.On() {
		return err
	}
	owner := t.Owner
	stop, err := s.breakerTrip(ctx, p, set, t.Agent, t.Assignee, &owner)
	if err != nil {
		slog.WarnContext(ctx, "cortacircuitos: no se pudo comprobar; no se frena", "proyecto", p.Slug, "agente", t.Agent, "error", err)
		return nil
	}
	if stop != nil {
		return &BreakerStopped{*stop}
	}
	return nil
}

// breakerTrip cuenta lo revertido a un agente y, si llega, lo frena y avisa. nil sin error: no llega.
func (s *Service) breakerTrip(ctx context.Context, p conv.Project, set Breaker, agent string, account, responsible *uuid.UUID) (*BreakerStop, error) {
	now := s.Now()
	since := now.Add(-time.Duration(set.Hours) * time.Hour)
	lifted, err := s.q.BreakerLastLift(ctx, store.BreakerLastLiftParams{ProjectID: p.ID, Agent: agent, AgentUser: account})
	if err != nil {
		return nil, err
	}
	if lifted.Time.After(since) {
		since = lifted.Time
	}
	rows, err := s.q.BreakerReverted(ctx, store.BreakerRevertedParams{ProjectID: p.ID, Since: queueTime(since), Agent: agent})
	if err != nil || len(rows) < set.Reverts {
		return nil, err
	}
	var txs []int64
	people, jig := map[string]bool{}, ""
	for _, r := range rows {
		if slices.Contains(txs, r.Tx) {
			continue
		}
		counts := false
		if strings.EqualFold(r.RevertedBy, verifierName) {
			// El nombre no lo prueba (por el socket cualquiera firma así): lo prueba el informe que solo escribe el verificador.
			if s.Jig == nil {
				continue
			}
			if jig == "" {
				pr, err := s.q.GetProjectByID(ctx, p.ID)
				if err != nil {
					return nil, err
				}
				if pr.JigdDoubtMs != nil || pr.JigdUnlinkedName != nil {
					return nil, errors.New("el proyecto no tiene un enlace seguro con jig")
				}
				jig = pr.JigdProject
			}
			show, err := s.Jig.Show(ctx, jig, uint64(r.RevertTx))
			if err != nil {
				return nil, err
			}
			counts = show.ByVerifier()
		} else {
			person, seen := people[r.RevertedBy]
			if !seen {
				u, err := s.q.GetUserByHandleLower(ctx, r.RevertedBy)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
				person = err == nil && u.Kind == "person"
				people[r.RevertedBy] = person
			}
			counts = person
		}
		if counts {
			txs = append(txs, r.Tx)
		}
	}
	if len(txs) < set.Reverts {
		return nil, nil
	}
	row, err := s.q.BreakerStopInsert(ctx, store.BreakerStopInsertParams{ProjectID: p.ID, Agent: agent, AgentUser: account,
		Responsible: responsible, Txs: txs, Hours: int32(set.Hours), StoppedAt: queueTime(now)})
	if errors.Is(err, pgx.ErrNoRows) { // otro lo frenó a la vez: él avisa
		row, err = s.q.BreakerStopFor(ctx, store.BreakerStopForParams{ProjectID: p.ID, Agent: agent, AgentUser: account})
		if err != nil {
			return nil, err
		}
		stop := breakerStopOf(row)
		return &stop, nil
	}
	if err != nil {
		return nil, err
	}
	stop := breakerStopOf(row)
	s.breakerAnnounce(ctx, p, row)
	if s.OnBreaker != nil {
		s.OnBreaker(ctx, p, stop)
	}
	return &stop, nil
}

// SweepBreaker mira, sin esperar a que pidan trabajo, a las cuentas de agente con algo revertido, y repite los avisos que no
// salieron. Un nombre sin cuenta se mira cuando pide de la cola.
func (s *Service) SweepBreaker(ctx context.Context, p conv.Project) error {
	set, err := s.Breaker(ctx, p)
	if err != nil || !set.On() {
		return err
	}
	since := s.Now().Add(-time.Duration(set.Hours) * time.Hour)
	agents, err := s.q.BreakerAgentAccounts(ctx, store.BreakerAgentAccountsParams{ProjectID: p.ID, Since: queueTime(since)})
	if err != nil {
		return err
	}
	var failed error
	for _, a := range agents {
		id := a.ID
		_, err := s.q.BreakerStopFor(ctx, store.BreakerStopForParams{ProjectID: p.ID, Agent: a.Handle, AgentUser: &id})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.breakerTrip(ctx, p, set, a.Handle, &id, a.ResponsibleUserID)
		}
		failed = errors.Join(failed, err)
	}
	open, err := s.q.BreakerStopsOpen(ctx, p.ID)
	if err != nil {
		return errors.Join(failed, err)
	}
	for _, row := range open {
		if !row.NoticedAt.Valid {
			s.breakerAnnounce(ctx, p, row)
		}
	}
	return failed
}

// breakerAnnounce avisa a quien mantiene y a quien responde por el agente y lo da por avisado; si falla, se repite en la
// pasada siguiente.
func (s *Service) breakerAnnounce(ctx context.Context, p conv.Project, row store.QueueBreakerStop) {
	err := s.breakerNotice(ctx, p, row)
	if err == nil {
		err = s.q.BreakerStopNoticed(ctx, store.BreakerStopNoticedParams{ID: row.ID, NoticedAt: queueTime(s.Now())})
	}
	if err != nil {
		slog.WarnContext(ctx, "cortacircuitos: no se pudo avisar", "proyecto", p.Slug, "agente", row.Agent, "error", err)
	}
}

// breakerNotice deja un solo aviso abierto por persona y proyecto, con todos los frenados.
func (s *Service) breakerNotice(ctx context.Context, p conv.Project, row store.QueueBreakerStop) error {
	var people []uuid.UUID
	if s.Maintainers != nil {
		m, err := s.Maintainers(ctx, p.ID)
		if err != nil {
			return err
		}
		people = slices.Clone(m)
	}
	if row.Responsible != nil {
		people = append(people, *row.Responsible)
	}
	if row.AgentUser != nil {
		u, err := s.q.GetUser(ctx, *row.AgentUser)
		if err != nil {
			return err
		}
		r, err := authz.Responsibles(ctx, s.q, u)
		if err != nil {
			return err
		}
		people = append(people, r...)
	}
	open, err := s.q.BreakerStopsOpen(ctx, p.ID)
	if err != nil {
		return err
	}
	full := p.OrgSlug + "/" + p.Slug
	title := full + ": la cola dejó de dar tareas a " + row.Agent + ", con " + breakerStopOf(row).Changes()
	if len(open) > 1 {
		names := make([]string, len(open))
		for k, o := range open {
			names[k] = o.Agent
		}
		title = fmt.Sprintf("%s: la cola dejó de dar tareas a %d agentes por reversiones (%s)", full, len(open), strings.Join(names, ", "))
	}
	href, raw, pid := "/"+full+"/issues/cola", []byte("{}"), p.ID
	sent := map[uuid.UUID]bool{}
	for _, u := range people {
		if sent[u] || s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		sent[u] = true
		_, err := s.q.QueueNoticeBump(ctx, store.QueueNoticeBumpParams{UserID: u, ProjectID: pid, Subject: breakerSubject, Title: title, Href: href, Detail: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQueue),
				Urgency: string(notify.Immediate), Subject: breakerSubject, Title: title, Href: href, Detail: raw})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) breakerNoticesDone(ctx context.Context, p conv.Project) {
	if err := s.q.QueueNoticesDone(ctx, store.QueueNoticesDoneParams{ProjectID: p.ID, Subject: breakerSubject}); err != nil {
		slog.WarnContext(ctx, "cortacircuitos: no se pudo cerrar el aviso", "proyecto", p.Slug, "error", err)
	}
}
