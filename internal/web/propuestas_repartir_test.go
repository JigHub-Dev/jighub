package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// El formulario de reparto: elegir grupo por archivo y título por grupo saca las propuestas nuevas; un fallo conserva lo
// elegido; sin sesión no se ve.
func TestRepartirDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Dos cosas"}, "modo": {"archivo"},
		"ruta": {"docs/una.md", "docs/otra.md", ""}, "contenido": {"# Una\n", "# Otra\n", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("sembrar: %d %s", w.Code, w.Body.String())
	}
	prop := w.Header().Get("Location")
	if w = e.get(t, prop); !strings.Contains(w.Body.String(), prop+"/repartir") {
		t.Fatalf("falta el enlace: %d", w.Code)
	}
	w = e.get(t, prop+"/repartir")
	for _, want := range []string{`name="archivo:docs/una.md"`, `name="titulo-2"`, `name="encadenar"`, "Se queda en #1"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("formulario sin %s: %d", want, w.Code)
		}
	}
	form := url.Values{"version": {"1"}, "archivo:docs/una.md": {"1"}, "archivo:docs/otra.md": {"2"}, "titulo-1": {"Solo una"}}
	w = e.postForm(t, prop+"/repartir", form)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "el título es obligatorio") || !strings.Contains(w.Body.String(), `value="Solo una"`) {
		t.Fatalf("sin título: %d %s", w.Code, w.Body.String())
	}
	form.Set("titulo-2", "Solo otra")
	if w = e.postForm(t, prop+"/repartir", form); w.Code != http.StatusSeeOther {
		t.Fatalf("repartir: %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{"/equipo/jig/propuestas/2", "/equipo/jig/propuestas/3"} {
		if w = e.get(t, p); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Repartida de") {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
	e.cookie = nil
	if w = e.get(t, prop+"/repartir"); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
