package authz_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// rUnFallo falla la primera lectura de un proyecto por su id mientras esté armado.
type rUnFallo struct {
	store.Querier
	armado bool
}

func (r *rUnFallo) GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error) {
	if r.armado {
		r.armado = false
		return store.Project{}, errors.New("se cortó la base")
	}
	return r.Querier.GetProjectByID(ctx, id)
}

// Si no se puede leer el proyecto, decidir es un error.
func TestErroresRDecidirSinLeerElProyecto(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	q := &rUnFallo{Querier: w.q}
	az := authz.New(q)
	actor, res := authz.ActorOf(w.teamer), authz.Resource{Kind: authz.KindProject, ProjectID: w.priv.ID}

	if d, err := az.Decide(ctx, actor, authz.ProjectRead, res); err != nil || !d.Allowed {
		t.Fatalf("de partida lo lee: %v %+v", err, d)
	}
	if _, err := w.pool.Exec(ctx, `UPDATE organizations SET require_strong_auth = true WHERE id = $1`, w.org.ID); err != nil {
		t.Fatal(err)
	}
	if d, err := az.Decide(ctx, actor, authz.ProjectRead, res); err != nil || d.Allowed {
		t.Fatalf("con la política puesta no: %v %+v", err, d)
	}
	q.armado = true
	if d, err := az.Decide(ctx, actor, authz.ProjectRead, res); err == nil || d.Allowed {
		t.Fatalf("sin poder leer el proyecto se esperaba un error: %v %+v", err, d)
	}
	if q.armado {
		t.Fatal("no se llegó a leer el proyecto")
	}
}
