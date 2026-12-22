package web_test

import (
	"net/http"
	"testing"

	"jighub/internal/config"
)

// Sin sitio, la portada se rechaza antes de leerla y no queda guardada.
func TestPortadaSinSitioNoSeGuarda(t *testing.T) {
	e := newCloudEnv(t, func(c *config.Config) { c.OwnerStorageMB = 3 })
	e.login(t)
	lastJigd.bytes["jig"] = 0
	w := e.postCover(t, "/equipo/jig/ajustes/portada", origin, photo(t))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("subir: %d", w.Code)
	}
	expect(t, e.follow(t, w, w.Header().Get("Location")), 200, "No queda espacio")
	expect(t, e.get(t, "/equipo/jig/portada"), 404)
}
