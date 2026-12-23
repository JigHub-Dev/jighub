package web_test

import (
	"net/http"
	"strings"
	"testing"
)

// En modo privado (internal/politica) el sitio de un proyecto público pide sesión en su propio dominio, con el mismo pase que
// el de un proyecto privado: la cookie de jighub no llega al dominio de los sitios.
func TestSitioEnModoPrivadoSeAbreConSesion(t *testing.T) {
	e := newSiteEnv(t, "public")
	expect(t, e.visit("GET", siteTestHost, "/"), 200, "PORTADA")
	e.exec(t, `INSERT INTO instance_settings (key, value) VALUES ('modo_privado', 'true')`)

	if w := e.visit("GET", siteTestHost, "/"); w.Code != http.StatusFound || strings.Contains(w.Body.String(), "PORTADA") {
		t.Fatalf("sin sesión: %d %.200s", w.Code, w.Body.String())
	}
	c := e.siteSession(t)
	w := e.visit("GET", siteTestHost, "/", c)
	expect(t, w, 200, "PORTADA")
	if got := w.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("caché: %q", got)
	}
	e.exec(t, `DELETE FROM sessions`)
	if w := e.visit("GET", siteTestHost, "/", c); w.Code != http.StatusFound {
		t.Fatalf("con la sesión cerrada: %d", w.Code)
	}
}
