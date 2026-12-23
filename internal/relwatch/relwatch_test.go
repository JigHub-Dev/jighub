package relwatch

import (
	"slices"
	"testing"
)

func TestWant(t *testing.T) {
	movable := map[string]uint64{"produccion": 3}
	watched := map[string]bool{"viejo": true}
	want, unknown := Want([]string{"produccion", "entorno-*", "viejo", "no-hay", "entorno/*"}, movable, watched)
	if len(want) != 3 || want["produccion"] != 3 || want["entorno-*"] != 0 {
		t.Errorf("se vigila %v", want)
	}
	if !slices.Equal(unknown, []string{"no-hay", "entorno/*"}) {
		t.Errorf("desconocidos %v", unknown)
	}
	if got := matching("entorno-*", map[string]uint64{"entorno-qa": 1, "entorno": 2, "produccion": 3}); len(got) != 1 || got["entorno-qa"] != 1 {
		t.Errorf("encajan %v", got)
	}
}
