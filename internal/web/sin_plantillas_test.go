package web_test

import (
	"path/filepath"
	"testing"
)

// Las plantillas viven en vistas/v<zona>: una en internal/web vuelve a engordar el paquete que se partió.
func TestLasPlantillasVivenEnVistas(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	if err != nil || len(files) > 0 {
		t.Errorf("plantillas fuera de vistas/: %v %v", files, err)
	}
}
