package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestPlantillasDePropuestaEnElFormulario(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const fallo = ".jighub/PROPUESTA_TEMPLATE/fallo.md"
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{
		".jighub/PROPUESTA.md": "## Qué cambia\n",
		fallo:                  "---\nname: Arreglo de un fallo\nabout: Qué pasaba y cómo se probó\n---\n## Qué pasaba\n",
	}
	lastJigd.mu.Unlock()
	e.touchPaths(t, "jig", ".jighub/PROPUESTA.md", fallo)

	has := func(what, body string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(body, w) {
				t.Errorf("%s: falta %q", what, w)
			}
		}
	}
	has("sin pedir ninguna", e.get(t, "/equipo/jig/propuestas/nueva").Body.String(),
		"Arreglo de un fallo", "Qué pasaba y cómo se probó", "Sin plantilla", ">## Qué cambia")
	has("pedida en la dirección", e.get(t, "/equipo/jig/propuestas/nueva?plantilla=fallo").Body.String(), ">## Qué pasaba")
	has("una que no hay", e.get(t, "/equipo/jig/propuestas/nueva?plantilla=nada").Body.String(), "no tiene la plantilla «nada»", ">## Qué cambia")

	change := func(body string) string {
		t.Helper()
		w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"usar_plantilla": {"1"}, "plantilla": {"fallo"}, "descripcion": {body},
			"modo": {"parche"}, "parche": {"mi parche"}, "ruta": {"docs/a.md", "", ""}, "contenido": {"mi archivo", "", ""}})
		if w.Code != http.StatusOK {
			t.Fatalf("cambiar de plantilla: %d", w.Code)
		}
		return w.Body.String()
	}
	// Una plantilla sin tocar se sustituye; lo escrito en cualquier modo de subida vuelve.
	b := change("## Qué cambia\r\n")
	has("sin tocar", b, ">## Qué pasaba", "mi parche", "docs/a.md", "mi archivo")
	// Lo que escribió quien propone no se pisa: la otra plantilla se enseña aparte.
	b = change("mi explicación")
	has("con texto propio", b, ">mi explicación", "tiene texto tuyo", "## Qué pasaba")
	if strings.Contains(b, ">## Qué pasaba\n</textarea>") {
		t.Error("la plantilla pisó lo escrito")
	}
	if strings.Contains(e.get(t, "/equipo/jig/propuestas").Body.String(), "mi explicación") {
		t.Error("cambiar de plantilla no propone nada")
	}
	has("cómo contribuir", e.get(t, "/equipo/jig/contribuir").Body.String(), "/equipo/jig/propuestas/nueva?plantilla=fallo", "Arreglo de un fallo")
}
