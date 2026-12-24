package issues

// Tomar solo de un plan: quien reparte un issue en tareas puede mandar a sus subagentes a por lo suyo sin que cojan el resto
// de la cola. Solo estrecha lo que se puede tomar; las consultas de la cola son las mismas.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// PlanNumbers son los números que cuelgan de #under en este proyecto, él incluido: lo que Taker.Only deja tomar.
func (s *Service) PlanNumbers(ctx context.Context, p conv.Project, under int) (map[int]bool, error) {
	tree, err := s.Tree(ctx, p, under)
	if err != nil {
		return nil, err
	}
	out := map[int]bool{under: true}
	for _, n := range tree.Flat() {
		if n.Project == "" {
			out[n.Number] = true
		}
	}
	return out, nil
}

// Pausar un plan (docs/diseno/COLA-DE-AGENTES.md, «Pausar un plan»): ni el issue ni lo que cuelga de él se reparte, y quien ya
// tiene algo lo renueva, lo entrega o lo suelta. El resto de la cola sigue. Los permisos los deciden la API, `jh` y MCP, que
// pasan por ella: como pausar el reparto entero, es cosa de una persona.

// PlanPause es un plan con el reparto en pausa.
type PlanPause struct {
	Number int // el issue del que cuelga
	QueuePause
}

// PlanCovered es el rechazo de reanudar un issue que no tiene pausa propia pero está dentro de un plan pausado.
type PlanCovered struct{ Plan int }

func (e *PlanCovered) Error() string {
	return fmt.Sprintf("lo alcanza la pausa del plan #%d: reanuda ese", e.Plan)
}

func planPausedWaiting(plan int) string {
	return fmt.Sprintf("plan #%d en pausa: lo reanuda una persona", plan)
}

// PausePlan deja de repartir #number y lo que cuelga de él. changed es falso si ya estaba pausado: se queda quién y desde cuándo.
func (s *Service) PausePlan(ctx context.Context, p conv.Project, number int, by uuid.UUID, reason string) (changed bool, err error) {
	reason, _, err = attemptText(reason, queuePauseMax, ErrQueuePauseReason)
	if err != nil {
		return false, err
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// El mismo cierre que tomar: ninguna toma queda a medias de la pausa.
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		if i.State != "open" {
			return ErrState
		}
		n, err := q.PlanPauseSet(ctx, store.PlanPauseSetParams{IssueID: i.ID, ProjectID: p.ID, Now: queueTime(s.Now()), ByUser: by, Reason: reason})
		changed = n > 0
		return err
	})
	return changed, err
}

// ResumePlan vuelve a repartir el plan de #number. changed es falso si no estaba pausado; *PlanCovered, si lo para uno de arriba.
func (s *Service) ResumePlan(ctx context.Context, p conv.Project, number int) (changed bool, err error) {
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		i, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		n, err := q.PlanPauseClear(ctx, store.PlanPauseClearParams{IssueID: i.ID, ProjectID: p.ID})
		if err != nil || n > 0 {
			changed = n > 0
			return err
		}
		paused, err := planPaused(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if plan := paused[number]; plan != 0 {
			return &PlanCovered{Plan: plan}
		}
		return nil
	})
	return changed, err
}

// PausedPlans son los planes pausados del proyecto, por número.
func (s *Service) PausedPlans(ctx context.Context, p conv.Project) ([]PlanPause, error) {
	rows, err := s.q.PlanPauses(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]PlanPause, len(rows))
	for k, r := range rows {
		out[k] = PlanPause{Number: int(r.Number), QueuePause: QueuePause{At: r.PausedAt.Time, By: r.PausedHandle, Reason: claves.Redact(r.Reason)}}
	}
	return out, nil
}

// PlanPauseOf es la pausa que alcanza a #number, suya o de un issue de arriba; nil si ninguna.
func (s *Service) PlanPauseOf(ctx context.Context, p conv.Project, number int) (*PlanPause, error) {
	paused, err := planPaused(ctx, s.q, p.ID)
	if err != nil || paused[number] == 0 {
		return nil, err
	}
	all, err := s.PausedPlans(ctx, p)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if x.Number == paused[number] {
			return &x, nil
		}
	}
	return nil, nil
}

// markPlanPauses pone en cada issue de la lista el plan en pausa que lo alcanza.
func markPlanPauses(ctx context.Context, q store.Querier, project uuid.UUID, items []QueueItem) error {
	paused, err := planPaused(ctx, q, project)
	if err != nil {
		return err
	}
	for k := range items {
		items[k].PlanPaused = paused[items[k].Number]
	}
	return nil
}

// planPaused dice, de cada issue que alguna pausa alcanza, de qué plan es la pausa.
func planPaused(ctx context.Context, q store.Querier, project uuid.UUID) (map[int]int, error) {
	rows, err := q.PlanPaused(ctx, store.PlanPausedParams{ProjectID: project, MaxDepth: MaxDepth})
	if err != nil {
		return nil, err
	}
	out := make(map[int]int, len(rows))
	for _, r := range rows {
		out[int(r.Number)] = int(r.Plan)
	}
	return out, nil
}
