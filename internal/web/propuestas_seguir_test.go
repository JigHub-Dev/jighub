package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// El panel «Avisos» de una propuesta: quien la abre la sigue y puede silenciarla, del todo o no, y volver.
func TestSeguirPropuestaDesdeLaFicha(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	ficha := func(want string) {
		t.Helper()
		w := e.get(t, "/equipo/jig/propuestas/1")
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, `id="avisos"`) || !strings.Contains(b, want) {
			t.Fatalf("ficha: %d, falta %q", w.Code, want)
		}
	}
	ficha("Sigues esta propuesta")
	for _, paso := range [][2]string{
		{"silenciar", "La silenciaste. Solo te avisamos"},
		{"silenciar-todo", "La silenciaste del todo"},
		{"seguir", "Sigues esta propuesta"},
	} {
		w = e.postForm(t, "/equipo/jig/propuestas/1/suscripcion", url.Values{"accion": {paso[0]}})
		if w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "#avisos") {
			t.Fatalf("%s: %d %q", paso[0], w.Code, w.Header().Get("Location"))
		}
		ficha(paso[1])
	}
	if w = e.postForm(t, "/equipo/jig/propuestas/99/suscripcion", url.Values{"accion": {"seguir"}}); w.Code != http.StatusNotFound {
		t.Fatalf("propuesta que no existe: %d", w.Code)
	}
}
