package vistazo

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/prevision"
	"jighub/internal/store"
)

// Forecast es cuándo se quedaría el enjambre del proyecto sin trabajo o sin presupuesto (internal/prevision). Como el
// vistazo, es solo de miembros: a quien no lo es le llega nil.
func (s Sources) Forecast(ctx context.Context, actor authz.Actor, p store.Project, cp conv.Project) (*prevision.Forecast, error) {
	if actor.IsAnonymous() || !s.Authz.Member(ctx, actor, authz.ProjectRes(p)) {
		return nil, nil
	}
	return prevision.Sources{Q: s.Q, Budgets: s.Budgets, Issues: s.Issues}.Load(ctx, p, cp)
}
