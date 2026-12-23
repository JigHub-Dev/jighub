package api

import (
	"testing"

	"jighub/internal/community"
)

// Todo estándar que no se cambia en los ajustes dice en qué ruta se añade.
func TestEstandaresDeArchivoTienenRuta(t *testing.T) {
	for _, s := range community.StandardsOf(community.StandardInput{}) {
		path := community.StandardPath(s.Key)
		if s.Setting && path != "" {
			t.Errorf("%s se cambia en ajustes y además tiene ruta %q", s.Key, path)
		}
		if !s.Setting && path == "" {
			t.Errorf("%s no dice en qué ruta se añade", s.Key)
		}
	}
}
