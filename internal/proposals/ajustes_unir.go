package proposals

// Los dos ajustes de la página de propuestas que no son de revisión: exigir conversaciones resueltas antes de unir y el cierre
// de las que se quedan sin movimiento. Una sola vía para la web y la API, con la misma regla para un agente en las dos.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// ErrAgentResolvedRule: un agente intentó dejar de exigir las conversaciones resueltas.
var ErrAgentResolvedRule = errors.New("un agente puede encender «exigir conversaciones resueltas», pero no apagarlo: eso lo hace una persona que mantenga el proyecto. No se cambió nada")

// ErrAgentStaleRule: un agente intentó cambiar el cierre de las propuestas sin movimiento.
var ErrAgentStaleRule = errors.New("el cierre de las propuestas sin movimiento lo cambia una persona que mantenga el proyecto: un agente puede leerlo. No se cambió nada")

// mayChangeSettings es lo que se pide a quien cambia un ajuste de propuestas.
func (s *Service) mayChangeSettings(ctx context.Context, p store.Project, u store.User) error {
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return fail("El proyecto está archivado: es de solo lectura. No se cambió nada.")
	}
	return nil
}

// ChangeRequireResolved enciende o apaga la exigencia, y queda en la auditoría como las demás reglas del proyecto. Un agente
// solo puede encenderla.
func (s *Service) ChangeRequireResolved(ctx context.Context, p store.Project, u store.User, on bool) error {
	if err := s.mayChangeSettings(ctx, p, u); err != nil {
		return err
	}
	actor := actorFor(ctx, u)
	return s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		// Con la fila del proyecto tomada, lo que una persona enciende a la vez no lo pisa el guardado de un agente.
		if _, err := q.LockProjectVisibility(tx, p.ID); err != nil {
			return err
		}
		cur, err := q.GetProposalSettings(tx, p.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if cur.RequireResolved == on {
			return nil
		}
		if actor.Kind == "agent" && !on {
			return ErrAgentResolvedRule
		}
		if err := q.SetProposalRequireResolved(tx, store.SetProposalRequireResolvedParams{ProjectID: p.ID, RequireResolved: on}); err != nil {
			return err
		}
		rules := func(v bool) map[string]any { return map[string]any{"conversaciones_resueltas": v} }
		return audit.Write(tx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRulesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
			Detail: map[string]any{"antes": rules(cur.RequireResolved), "después": rules(on)}}.By(actor))
	})
}

// ChangeStaleSettings guarda el plazo de las propuestas sin movimiento. Cierra trabajo ajeno, así que lo cambia una persona.
func (s *Service) ChangeStaleSettings(ctx context.Context, p store.Project, u store.User, st StaleSettings) error {
	before, err := s.StaleSettings(ctx, p)
	if err != nil || before == st {
		return err
	}
	actor := actorFor(ctx, u)
	if actor.Kind == "agent" {
		return ErrAgentStaleRule
	}
	if err := s.mayChangeSettings(ctx, p, u); err != nil {
		return err
	}
	rules := func(v StaleSettings) map[string]any {
		return map[string]any{"sin_movimiento": v.Enabled, "aviso_dias": v.Days, "cierre_dias": v.CloseDays}
	}
	return s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		if err := saveStale(tx, q, p, st); err != nil {
			return err
		}
		return audit.Write(tx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectRulesChanged, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
			Detail: map[string]any{"antes": rules(before), "después": rules(st)}}.By(actor))
	})
}
