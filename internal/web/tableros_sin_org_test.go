package web_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/store"
)

// «Tableros» del menú sin estar en ninguna organización no acaba en un 404: lleva a «Organizaciones». La dirección de los
// tableros de una organización que no se ve sigue respondiendo 404.
func TestTablerosSinOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.sql(t, `UPDATE organizations SET private = true WHERE slug = 'equipo'`)
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	if w := e.get(t, "/tableros"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/orgs" {
		t.Fatalf("/tableros: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/equipo/tableros"), http.StatusNotFound)
}
