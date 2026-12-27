package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La lista de versiones no enseña una versión sin archivos, como si no tuviera, cuando no los pudo leer.
func TestErroresRArchivosDeLaListaDeVersiones(t *testing.T) {
	const base, aviso = "/equipo/jig/versiones", "No se pudieron leer los archivos de estas versiones"
	for _, tabla := range []string{"release_attachments", "release_assets"} {
		t.Run(tabla, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if w := e.postForm(t, base, url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"borrador"}}); w.Code != http.StatusSeeOther {
				t.Fatalf("crear: %d", w.Code)
			}
			if page := expect(t, e.get(t, base), http.StatusOK, "/versiones/v1"); strings.Contains(page, aviso) {
				t.Fatal("avisa sin que falle nada")
			}
			e.sql(t, "ALTER TABLE "+tabla+" RENAME TO "+tabla+"_fuera")
			expect(t, e.get(t, base), http.StatusOK, "/versiones/v1", aviso)
		})
	}
}
