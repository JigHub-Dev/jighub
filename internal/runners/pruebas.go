package runners

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/scope"
	"jighub/internal/store"
)

// recentRunner es cuánto se sigue esperando a una máquina que no se conecta.
const recentRunner = 7 * 24 * time.Hour

// Testers dice qué máquinas pueden probar hoy un proyecto: las asignadas cuyo siguiente token lo incluiría. Una máquina cuya
// dueña dejó de administrarlo sigue renovando su token y marcándose como vista, pero ya no cuenta. Cumple jigd.Maquinas.
type Testers struct {
	q  store.Querier
	az *authz.Authorizer
}

// TestersOf lee el registro por q.
func TestersOf(q store.Querier) Testers { return Testers{q: q, az: authz.New(q)} }

// LastSeen es la última señal de una máquina que puede probar el proyecto; cero si no hay ninguna.
func (t Testers) LastSeen(ctx context.Context, project uuid.UUID) (time.Time, error) {
	p, err := t.q.GetProjectByID(ctx, project)
	if err != nil {
		return time.Time{}, err
	}
	list, err := t.q.ListProjectRunners(ctx, project)
	if err != nil {
		return time.Time{}, err
	}
	// Decide el permiso de la dueña, como al emitir el token: la sesión de quien mira la página no pinta nada.
	ctx = authz.WithoutSession(ctx)
	want := scope.Project(p.JigdProject, scope.Run)
	for _, r := range list {
		scopes, err := tokenScopes(ctx, t.q, t.az, r, uuid.Nil)
		if err != nil {
			return time.Time{}, err
		}
		if slices.Contains(scopes, want) {
			return r.LastSeenAt.Time, nil
		}
	}
	return time.Time{}, nil
}

// ProjectHasRecentRunner dice si una máquina que puede probar el proyecto dio señales en los últimos 7 días.
func (t Testers) ProjectHasRecentRunner(ctx context.Context, project uuid.UUID) (bool, error) {
	seen, err := t.LastSeen(ctx, project)
	return err == nil && time.Since(seen) < recentRunner, err
}
