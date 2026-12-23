package webhooks

import (
	"context"
	"strconv"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Un plan es un issue con sus sub-tareas. Cuándo se crea y cuándo quedan todas cerradas se ve en el propio issue, así que lo
// recibe cualquier webhook y quien recoge eventos; solo números, nada de lo escrito.

// PlanCreated avisa de un plan recién creado (issues.Service.OnPlanCreated).
func (b Bridge) PlanCreated(ctx context.Context, p conv.Project, by conv.Actor, plan issues.Plan) {
	tasks := make([]int, len(plan.Tasks))
	for k, t := range plan.Tasks {
		tasks[k] = t.Number
	}
	b.planEmit(ctx, p, PlanCreated, by, plan.Parent, map[string]any{"tasks": tasks})
}

// PlanCompleted avisa de que se cerró la última sub-tarea abierta de un issue (issues.Service.OnPlanDone).
func (b Bridge) PlanCompleted(ctx context.Context, p conv.Project, by conv.Actor, number, total int) {
	b.planEmit(ctx, p, PlanCompleted, by, number, map[string]any{"total": total})
}

func (b Bridge) planEmit(ctx context.Context, p conv.Project, typ string, by conv.Actor, number int, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		return
	}
	data["number"] = number
	data["url"] = b.S.ProjectURL(org, full, "/issues/"+strconv.Itoa(number))
	ev := Event{Org: org, Project: full, Type: typ, Actor: by.Name, Data: data}
	b.withLabels(ctx, &ev, "issue", strconv.Itoa(number))
	b.record(ctx, ev, by.UserID, 0)
	b.S.Emit(ctx, ev)
}
