package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La hoja de ruta: vencidos, lo que viene por mes, y que la de la organización no enseñe nada a quien no puede leer
// (docs/diseno/HOJA-DE-RUTA.md).
func TestHojaDeRuta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig"
	e.post(t, base+"/hitos", url.Values{"titulo": {"ya tocaba"}, "fecha": {"2020-01-15"}}, nil)
	e.post(t, base+"/hitos", url.Values{"titulo": {"lo que viene"}, "fecha": {"2099-03-02"}}, nil)
	e.post(t, base+"/hitos", url.Values{"titulo": {"algun dia"}}, nil)

	page := base + "/hoja-de-ruta"
	expect(t, e.get(t, page), 200, "Vencidos", "ya tocaba", "Para marzo de 2099", "lo que viene", "Sin fecha", "algun dia", `href="`+base+`/hitos/`)
	expect(t, e.get(t, "/orgs/equipo/hoja-de-ruta"), 200, "Solo salen los proyectos que puedes leer", "jig · ya tocaba")

	// El proyecto es privado: sin cuenta responde como lo que no existe, y la de la organización no lo nombra.
	owner := e.cookie
	e.cookie = nil
	expect(t, e.get(t, page), http.StatusNotFound)
	if b := body(e.get(t, "/orgs/equipo/hoja-de-ruta")); strings.Contains(b, "ya tocaba") {
		t.Fatal("la de la organización enseña hitos de un proyecto privado")
	}

	// Público: se ve sin cuenta.
	e.cookie = owner
	p, err := e.q.GetProject(t.Context(), store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(t.Context(), store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	expect(t, e.get(t, page), 200, "ya tocaba")
	expect(t, e.get(t, "/orgs/equipo/hoja-de-ruta"), 200, "jig · ya tocaba")
}
