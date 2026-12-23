package web_test

import (
	"net/url"
	"testing"
)

// La página de informes de un tablero: se publica, se ve en el tablero y sin cuenta no asoma en uno interno.
func TestPaginaDeInformesDeTablero(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.post(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}}, nil)
	const page = "/equipo/tableros/1/informes"
	expect(t, e.get(t, page), 200, "Todavía no hay informes", "Publicar un informe")
	e.post(t, page, url.Values{"estado": {"at_risk"}, "texto": {"falta lo de red"}, "volver": {page}}, nil)
	expect(t, e.get(t, page), 200, "En riesgo", "falta lo de red")
	expect(t, e.get(t, "/equipo/tableros/1"), 200, "En riesgo", `href="`+page+`"`)
	e.cookie = nil
	expect(t, e.get(t, page), 404)
}
