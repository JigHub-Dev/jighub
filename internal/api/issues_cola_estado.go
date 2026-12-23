package api

// GET .../issues/{number} dice además cómo está el issue en la cola de agentes (`queue`): quién lo tiene y hasta cuándo, qué
// lleva hecho, o por qué no se reparte. Es la misma fila que GET .../queue y la ve quien puede ver la cola: los miembros.

import (
	"context"
	"log/slog"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// issueInQueue devuelve nil si el issue no está en la cola o quien pregunta no es del proyecto. Un fallo se apunta y no
// impide leer el issue.
func (a *API) issueInQueue(ctx context.Context, c caller, p store.Project, cp conv.Project, i issues.Issue) *queueItemJSON {
	if i.State != "open" || c.actor.IsAnonymous() || !a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
		return nil
	}
	// Casi ningún issue está en la cola: se mira uno antes de leerla entera.
	state, err := a.iss.Issues.Queued(ctx, i.ID)
	if err != nil {
		slog.ErrorContext(ctx, "issue: no se pudo leer su sitio en la cola", "issue", i.Number, "error", err)
		return nil
	}
	if !state.In {
		return nil
	}
	items, err := a.iss.Issues.Queue(ctx, cp)
	if err != nil {
		slog.ErrorContext(ctx, "issue: no se pudo leer la cola", "issue", i.Number, "error", err)
		return nil
	}
	for _, it := range items {
		if it.Number == i.Number {
			j := queueItemView(it)
			j.Reasons = a.queueWhy(ctx, c, p, cp, []issues.QueueItem{it})[it.Number]
			if len(it.NoAccess) > 0 && a.can(ctx, c, authz.ProjectLand, p) {
				j.NoAccess = it.NoAccess
			}
			return &j
		}
	}
	return nil
}
