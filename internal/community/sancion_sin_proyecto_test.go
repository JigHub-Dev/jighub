package community_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

type sinElProyectoAMano struct{ store.Querier }

func (sinElProyectoAMano) GetProjectByID(context.Context, uuid.UUID) (store.Project, error) {
	return store.Project{}, errors.New("la base no contesta")
}

// Sin poder mirar quién mantiene el proyecto, no se sanciona a nadie.
func TestNoSeSancionaSiNoSeSabeQuienMantiene(t *testing.T) {
	e := newEnv(t)
	cora, _ := e.modTeam(t)
	svc := community.New(e.pool, sinElProyectoAMano{e.q})
	svc.SetAccess(func(context.Context, store.User, store.Project) (bool, bool) { return true, true }) // todos mantienen
	_, err := svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: e.ana, Target: cora, Level: community.StepBlock, Note: "Spam."})
	if err == nil {
		t.Error("se sancionó sin comprobar")
	}
	var n int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM sanctions`).Scan(&n); err != nil || n != 0 {
		t.Errorf("no debe quedar ninguna: %d %v", n, err)
	}
}
