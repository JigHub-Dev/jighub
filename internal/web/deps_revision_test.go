package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Una propuesta que toca un archivo de bloqueo enseña el panel; lo que cambia se pide al pulsar.
func TestRevisionDeDependenciasEnLaPropuesta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.srv.Proposals().SetTrunkSyncInline(true)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Añade un módulo"}, "modo": {"archivo"}, "base": {"1"},
		"ruta": {"herramienta/go.mod"}, "contenido": {"module example.com/herramienta\n\nrequire example.com/nuevo v1.2.0\n"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("proponer: %d %s", w.Code, w.Body.String())
	}
	b := expect(t, e.get(t, w.Header().Get("Location")), 200, "Revisar las dependencias")
	notContain(t, "sin pulsar", b, "Sobre la versión 1 de la propuesta")
	const page = "/equipo/jig/dependencias/revision?propuesta=1"
	panel := expect(t, e.getHX(t, page+"&parte=panel"), 200, "example.com/nuevo", "1.2.0", "versión 1")
	notContain(t, "el trozo", panel, "<html")
	expect(t, e.get(t, page), 200, "<html", "example.com/nuevo")
	expect(t, e.get(t, "/equipo/jig/dependencias/revision"), 404)

	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
