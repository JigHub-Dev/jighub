package web

import (
	"testing"

	"jighub/internal/migrate"
)

// Las escrituras de la wiki pasan del tope de un formulario corriente: la página, la imagen y el zip.
func TestTopeDeCuerpoDeLaWiki(t *testing.T) {
	for path, want := range map[string]int64{
		"/equipo/jig/wiki":                 wikiBodyLimit,
		"/equipo/jig/wiki/inicio":          wikiBodyLimit,
		"/equipo/jig/wiki/-/imagenes":      coverBodyLimit,
		"/equipo/jig/wiki/-/importar":      migrate.WikiZipMax + 64<<10,
		"/equipo/jig/issues":               bodyLimitWeb,
		"/orgs/equipo/wiki":                bodyLimitWeb,
		"/api/v1/projects/e/j/wiki/import": bodyLimitAPI,
	} {
		if got := bodyLimit(path); got != want {
			t.Errorf("%s: tope %d, quería %d", path, got, want)
		}
	}
}
