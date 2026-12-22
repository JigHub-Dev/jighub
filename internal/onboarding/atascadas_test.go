package onboarding

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
)

func TestLeftovers(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := rls.Maintenance(context.Background(), "prueba")
	id := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO project_import_writes (import_id, org_id, jigd_project, kept)
		VALUES ($1, $2, 'org-proyecto', 'tiene cambios que nadie de esta importación escribió')`, id, uuid.New()); err != nil {
		t.Fatal(err)
	}
	lista, err := Leftovers(ctx, pool)
	if err != nil || len(lista) != 1 || lista[0].ImportID != id || lista[0].JigdProject != "org-proyecto" || lista[0].Why == "" {
		t.Fatalf("lista: %+v %v", lista, err)
	}
	if name, err := ForgetLeftover(ctx, pool, id); err != nil || name != "org-proyecto" {
		t.Fatalf("olvidar: %q %v", name, err)
	}
	if _, err := ForgetLeftover(ctx, pool, id); !errors.Is(err, ErrNoLeftover) {
		t.Errorf("olvidar dos veces: %v", err)
	}
	if lista, err := Leftovers(ctx, pool); err != nil || len(lista) != 0 {
		t.Errorf("queda: %+v %v", lista, err)
	}
}
