package web_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/store"
)

// El estado de seguridad en la web: quien mantiene ve el detalle, quien solo lee un proyecto ve su fila sin cifras y no lo ve
// en la de la organización, y quien no lo lee (o no tiene sesión) no recibe nada de él. Se mira en el CSV, que lleva lo mismo.
func TestEstadoDeSeguridadEnLaWebPermisos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	owner := e.cookie
	user := func(handle string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	reader, outsider := user("lector"), user("ajeno")
	e.lectorDeJig(t, reader.ID)
	const project, org = "/equipo/jig/seguridad?format=csv", "/orgs/equipo/seguridad-de-proyectos?format=csv"

	expect(t, e.get(t, project), 200, "equipo/jig,true,")
	expect(t, e.get(t, org), 200, "equipo/jig,true,")
	expect(t, e.get(t, "/equipo/jig/seguridad?format=xml"), 400)

	e.sessionFor(t, reader.ID)
	expect(t, e.get(t, project), 200, "equipo/jig,false,,,,,,,,,,,,,,,,,,")
	b := body(e.get(t, org))
	notContain(t, "quien solo lee, en la organización", b, "equipo/jig,")

	e.sessionFor(t, outsider.ID)
	expect(t, e.get(t, project), 404)
	b = body(e.get(t, org))
	notContain(t, "de fuera, en la organización", b, "equipo/jig")

	e.cookie = nil
	for _, path := range []string{project, org} {
		if w := e.get(t, path); w.Code == http.StatusOK {
			t.Errorf("sin sesión, %s: %d", path, w.Code)
		}
	}
	e.cookie = owner
}
