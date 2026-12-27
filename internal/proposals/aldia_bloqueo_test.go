package proposals_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

type sinSaberBloqueos struct{ store.Querier }

func (sinSaberBloqueos) IsBlockedInProject(context.Context, store.IsBlockedInProjectParams) (bool, error) {
	return false, errors.New("la base no contesta")
}

// Sin poder mirar si la persona está limitada en el proyecto, no entra lo nuevo del original.
func TestTraerNoSigueSiNoSePuedeMirarElBloqueo(t *testing.T) {
	e := newPullEnv(t)
	q := store.New(e.pool)
	may := func(context.Context, authz.Action, store.Project) bool { return true }
	still := func(q store.Querier) error {
		e.svc.SetCommunity(community.New(e.pool, q))
		return e.svc.PullStill(e.ctx, e.fork.ID, e.orig.ID, e.ana.ID, may)
	}
	if err := still(q); err != nil {
		t.Fatalf("sin bloqueo debe poder: %v", err)
	}
	if err := still(sinSaberBloqueos{q}); err == nil {
		t.Error("sin saber si está limitada no debe seguir")
	}
}
