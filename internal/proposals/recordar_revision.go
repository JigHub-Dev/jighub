package proposals

// Recordatorio de revisiones pendientes: si el proyecto lo pide (review_reminder_days), a quien se le pidió revisar y no ha
// contestado se le avisa cuando en la propuesta no pasa nada desde hace esos días. Una vez por cada rato quieto, y no cierra
// nada: lo de cerrar por inactividad es de stale.go y avisa a otra persona. Lo dispara el reloj (internal/jobs).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxReminderDays es el plazo más largo que se puede pedir.
const MaxReminderDays = 90

// remindersPerPass es cuántos recordatorios salen como mucho en una vuelta del reloj; el resto, en la siguiente.
const remindersPerPass = 200

// ErrAgentReminderRule: un agente intentó cambiar el recordatorio.
var ErrAgentReminderRule = idioma.NuevoError(textos.RevisionPropuestasRecordatorioSoloPersonas)

// ReviewReminderDays es el plazo del proyecto (0: apagado).
func (s *Service) ReviewReminderDays(ctx context.Context, p store.Project) (int, error) {
	r, err := s.q.GetProposalSettings(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return int(r.ReviewReminderDays), err
}

// SetReviewReminderDays guarda el plazo. Solo una persona que mantenga el proyecto.
func (s *Service) SetReviewReminderDays(ctx context.Context, p store.Project, u store.User, days int) error {
	before, err := s.ReviewReminderDays(ctx, p)
	if err != nil || before == days {
		return err
	}
	if actorFor(ctx, u).Kind == "agent" {
		return ErrAgentReminderRule
	}
	if days < 0 || days > MaxReminderDays {
		return campoerr.Con(diTexto1(textos.RevisionPropuestasPlazoDelRecordatorio, MaxReminderDays), campoerr.Dato{Field: "review_reminder_days", Expected: "0 lo apaga", Max: MaxReminderDays}) // idioma: no (Expected es de la API)
	}
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return diTexto(textos.RevisionPropuestasProyectoArchivado)
	}
	return s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		if err := q.SetProposalReminderDays(tx, store.SetProposalReminderDaysParams{ProjectID: p.ID, ReviewReminderDays: int32(days)}); err != nil {
			return err
		}
		ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRulesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
			Detail: map[string]any{"antes": map[string]any{"recordar_revision_dias": before}, "después": map[string]any{"recordar_revision_dias": days}}}.By(actorFor(ctx, u)) // idioma: no (claves del registro)
		return audit.Write(tx, q, ev)
	})
}

// RemindPendingReviews manda los recordatorios que tocan, de todos los proyectos, y dice cuántos.
func (s *Service) RemindPendingReviews(ctx context.Context) (int, error) {
	if s.hub == nil {
		return 0, nil
	}
	now := s.now()
	due, err := s.q.ListDueReviewReminders(ctx, store.ListDueReviewRemindersParams{Now: tstz(now), MaxRows: remindersPerPass})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range due {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		ok, err := s.remindReview(ctx, r.ProjectID, r.Number, r.UserID, r.Title, int(now.Sub(r.Since.Time)/day))
		if err != nil {
			slog.Warn("propuestas: no se pudo recordar una revisión pendiente", "proyecto", r.ProjectID, "número", r.Number, "error", err)
			continue
		}
		if ok {
			sent++
		}
		// También sin mandar (ya no puede verla, o la silenció): así no vuelve a salir en cada vuelta.
		if err := s.q.SetProposalReviewReminded(ctx, store.SetProposalReviewRemindedParams{RemindedAt: tstz(now), ProjectID: r.ProjectID, Number: r.Number, UserID: r.UserID}); err != nil {
			return sent, err
		}
	}
	return sent, nil
}

func (s *Service) remindReview(ctx context.Context, project uuid.UUID, number int32, user uuid.UUID, title string, idle int) (bool, error) {
	p, err := s.q.GetProjectByID(ctx, project)
	if err != nil {
		return false, err
	}
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return false, err
	}
	if s.access != nil && !s.access.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p)) {
		return false, nil
	}
	if s.muted(ctx, p, int(number), user) {
		return false, nil
	}
	theirs := idioma.Con(ctx, u.Language) // el aviso va en el idioma de quien lo recibe
	return s.hub.Publish(ctx, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{user}, Actor: "jighub", Subject: subjectOf(number),
		Title: textos.RevisionPropuestasEsperaTuRevision.T(theirs, idle, number, title),
		Body:  textos.RevisionPropuestasNadaDesdeEntonces.T(theirs),
		Href:  s.Href(ctx, p, int(number)), Key: fmt.Sprintf("propuesta:%s:%d:recordar:%s:%d", p.ID, number, user, s.now().Unix()),
		Data: map[string]any{"number": number, "te_espera": true},
	})
}
