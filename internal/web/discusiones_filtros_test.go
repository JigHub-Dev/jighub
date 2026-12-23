package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// La caja de la lista de un proyecto entiende los filtros escritos, rechaza los que no existen y la búsqueda se guarda y
// vuelve a la misma lista.
func TestListaDeDiscusionesConFiltros(t *testing.T) {
	e, _, _ := discEnv(t)
	openDisc(t, e, "preguntas", "titulo-pregunta", "Texto.", nil)
	openDisc(t, e, "ideas", "titulo-idea", "Texto.", nil)
	const base = "/equipo/jig/discusiones"
	list := func(q string) string {
		t.Helper()
		return expect(t, e.get(t, base+"?q="+url.QueryEscape(q)), 200)
	}
	for q, want := range map[string]string{"is:sin-responder": "titulo-pregunta", "categoria:ideas": "titulo-idea", "-categoria:ideas autor:yo": "titulo-pregunta"} {
		b := list(q)
		other := "titulo-idea"
		if want == other {
			other = "titulo-pregunta"
		}
		if !strings.Contains(b, want) || strings.Contains(b, other) {
			t.Errorf("%q: quería solo %s", q, want)
		}
	}
	if b := list("asignado:ana"); !strings.Contains(b, "no se filtran por asignado") || strings.Contains(b, "titulo-idea") {
		t.Errorf("un filtro que no existe se dice y no se busca: %.300s", b)
	}

	const search = "is:sin-responder proyecto:equipo/jig"
	w := e.cpost(t, "/issues/vistas", url.Values{"de": {"discusiones"}, "q": {search}, "nombre": {"pendientes"}})
	to := base + "?q=" + url.QueryEscape(search)
	if w.Code != 303 || w.Header().Get("Location") != to {
		t.Fatalf("guardar: %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, to), 200, "pendientes", "Borrar «pendientes»", "titulo-pregunta")
}
