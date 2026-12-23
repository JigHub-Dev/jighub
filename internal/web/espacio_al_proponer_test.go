package web_test

import (
	"net/url"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Una cuenta sin espacio personal (las de SSO o SCIM no pasan por el alta): proponer lo dice y ofrece crearlo. Lo crea ella,
// queda lo que aceptó y no le da nada en lo ajeno.
func TestProponerSinEspacioPersonalOfreceCrearlo(t *testing.T) {
	e := newEnv(t, func(c *config.Config) {
		c.OpenOrgs = true
		c.LegalOwner, c.LegalAddress, c.LegalLaw = "Equipo", "Calle 1", "Colombia"
	})
	e.login(t)
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	luz := e.addUser(t, "luz", "", false) // creada después del arranque y sin pasar por el alta
	e.cookie = e.loginAs(t, "luz")

	const page, space = "/equipo/jig/propuestas/nueva", "/ajustes/espacio-personal"
	const spaces = `SELECT count(*) FROM org_origins WHERE created_by = $1 AND personal`
	expect(t, e.get(t, page), 200, "todavía no tiene espacio personal", `form="espacio-propio"`, "Derivar este proyecto", "/legal/condiciones")
	if n := e.cuenta(t, spaces, luz.ID); n != 0 {
		t.Fatalf("mirar no crea nada: %d espacios", n)
	}
	for range 2 { // pedirlo dos veces no crea dos
		w := e.postForm(t, space, url.Values{"volver": {page}})
		expect(t, w, 303)
		if to := w.Header().Get("Location"); to != page {
			t.Fatalf("vuelve a %q", to)
		}
	}
	for query, want := range map[string]int{
		spaces: 1,
		`SELECT count(*) FROM terms_acceptances WHERE user_id = $1 AND via = 'espacio'`: 1,
		`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id NOT IN
			(SELECT organization_id FROM org_origins WHERE created_by = $1 AND personal)`: 0,
		`SELECT count(*) FROM project_roles WHERE user_id = $1`: 0,
	} {
		if n := e.cuenta(t, query, luz.ID); n != want {
			t.Errorf("%s: %d, se esperaba %d", query, n, want)
		}
	}
	if b := expect(t, e.get(t, page), 200, "Derivar este proyecto"); strings.Contains(b, "espacio-propio") {
		t.Error("con espacio ya no se ofrece crearlo")
	}
	expect(t, e.get(t, "/equipo/jig/derivar"), 200, "luz (tú)")
}
