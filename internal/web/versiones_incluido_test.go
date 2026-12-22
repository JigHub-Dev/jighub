package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La página de un cambio dice en qué versión salió; uno posterior a todas, que todavía en ninguna.
func TestCambioDiceEnQueVersionSalio(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if b := body(e.get(t, "/equipo/jig/cambio/1")); strings.Contains(b, "ninguna versión") {
		t.Fatalf("sin versiones no hay nada que decir")
	}
	expect(t, e.postForm(t, "/equipo/jig/versiones", url.Values{"etiqueta": {"v0.1"}, "titulo": {"Primera"}, "cambio": {"1"}, "accion": {"publicar"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/equipo/jig/cambio/1"), http.StatusOK, "Desde <a", "/equipo/jig/versiones/v0.1")
	expect(t, e.get(t, "/equipo/jig/cambio/3"), http.StatusOK, "Todavía en ninguna versión")
}
