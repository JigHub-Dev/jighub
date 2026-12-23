package web

import (
	"jighub/internal/web/vistas/vbase"
	"slices"
	"testing"
)

// Los temas de la página van por frecuencia y, a igualdad, por nombre.
func TestOrgTopics(t *testing.T) {
	got := orgTopics([]vbase.CardVM{{Topics: []string{"web", "go"}}, {Topics: []string{"go", "cli"}}})
	if want := []string{"go", "cli", "web"}; !slices.Equal(got, want) {
		t.Errorf("%v, quería %v", got, want)
	}
}
