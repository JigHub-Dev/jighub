package webhooks

import (
	"context"

	"github.com/google/uuid"
)

// ErrandRead avisa de que un agente acusó un recado (issues.Service.OnErrandRead). Solo a los webhooks que lo marcan: no se
// anota en `events`, que leen todos los miembros y el recado no (docs/diseno/RECADOS.md), y no lleva lo que decía.
func (b Bridge) ErrandRead(ctx context.Context, project, errand uuid.UUID, agent string, by *uuid.UUID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, project)
	if !ok {
		return
	}
	data := map[string]any{"id": errand.String(), "agent": agent, "url": b.S.ProjectURL(org, full, "/enjambre/recados")}
	if by != nil {
		if u, err := b.S.q.GetUser(ctx, *by); err == nil {
			data["by"] = u.Handle
		}
	}
	b.S.Emit(ctx, Event{Org: org, Project: full, Type: AgentErrandRead, Data: data})
}
