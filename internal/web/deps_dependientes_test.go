package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// La página de dependientes sin manifiestos que declaren nada lo dice; sin sesión manda a entrar.
func TestPaginaDeDependientes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: equipo.ID, Slug: "vacio", Name: "Vacío", JigdProject: "vacio", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/equipo/vacio/dependencias/dependientes"), 200, "No declara ningún paquete")
	expect(t, e.get(t, "/equipo/nada/dependencias/dependientes"), 404)
	e.cookie = nil
	if w := e.get(t, "/equipo/vacio/dependencias/dependientes"); w.Code == 200 {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
