package api

import (
	"slices"
	"testing"
)

func TestLasRutasQueSeJuntanExisten(t *testing.T) {
	routes := rutasMontadas()
	for pattern := range batchRoutes {
		if !slices.Contains(routes, pattern) {
			t.Errorf("%s está en batchRoutes y no es una ruta de la API", pattern)
		}
	}
}
