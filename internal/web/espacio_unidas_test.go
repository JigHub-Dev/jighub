package web_test

import (
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/config"
)

// Ajustes → Espacio dice cuánto de lo unido no cuenta, y en el tope «Unir» se rechaza con el aviso de siempre.
func TestEspacioDiceLoUnido(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB, c.MergedFreeMB = 10, 100 })
	e.login(t)
	lastJigd.bytes["jig"] = 1 << 20
	for n, path := range []string{"docs/uno.md", "docs/dos.md"} {
		w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {path}, "modo": {"archivo"}, "ruta": {path, "", ""}, "contenido": {"# Guía\n", "", ""}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("crear %d: %d", n, w.Code)
		}
	}
	if w := e.postSeen(t, "/equipo/jig/propuestas/1/unir", url.Values{"version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("unir: %d %s", w.Code, w.Body.String())
	}
	expect(t, e.get(t, "/ajustes/espacio"), 200, "Propuestas unidas:", "no cuentan", "Dejan de contar hasta 100 MB", "los archivos que entraron no cuentan")

	lastJigd.bytes["jig"] = 10 << 20
	w := e.postSeen(t, "/equipo/jig/propuestas/2/unir", url.Values{"version": {"1"}})
	expect(t, w, http.StatusUnprocessableEntity, "No entró. No queda espacio")
}
