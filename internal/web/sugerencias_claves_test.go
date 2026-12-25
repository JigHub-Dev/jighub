package web_test

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

// El botón «Aplicar sugerencia» con algo que parece una clave lleva a la lista, que pide confirmarlo.
func TestElBotonDeSugerenciaDetieneUnaClave(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	lastJigd.conReglas()
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"```suggestion\nclave = " + key + "\n```\n"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	m := regexp.MustCompile(`action="(/equipo/jig/propuestas/1/sugerencia/[0-9a-f-]{36}[^"]*)"`).FindStringSubmatch(e.get(t, "/equipo/jig/propuestas/1").Body.String())
	if m == nil {
		t.Fatal("falta el botón")
	}
	page := expect(t, e.postForm(t, html.UnescapeString(m[1]), url.Values{"bloque": {"0"}}), 422, "parece que hay claves en docs/guia.md", `name="secreto" value="docs/guia.md"`)
	picked := regexp.MustCompile(`name="s" value="([^"]*)" checked`).FindStringSubmatch(page)
	if picked == nil {
		t.Fatal("la del botón llega marcada")
	}
	w = e.postForm(t, "/equipo/jig/propuestas/1/sugerencias", url.Values{"s": {picked[1]}, "version": {"1"}, "secreto": {"docs/guia.md"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("confirmada: %d %s", w.Code, body(w))
	}
}
