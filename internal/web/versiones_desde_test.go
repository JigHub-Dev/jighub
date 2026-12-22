package web

import (
	"testing"

	"jighub/internal/releases"
)

// Solo se cuentan los cambios de una versión publicada de principal cuando la punta va por delante.
func TestRelSinceCount(t *testing.T) {
	v := releases.Release{Tag: "v1", Tx: 10, Trunk: "principal"}
	st := &Status{Tip: 14}
	if n := relSinceCount(v, st); n != 4 {
		t.Errorf("publicada: %d", n)
	}
	draft, other := v, v
	draft.Draft, other.Trunk = true, "v1"
	for name, c := range map[string]struct {
		r  releases.Release
		st *Status
	}{"borrador": {draft, st}, "otro tronco": {other, st}, "sin estado": {v, nil}, "en la punta": {v, &Status{Tip: 10}}} {
		if n := relSinceCount(c.r, c.st); n != 0 {
			t.Errorf("%s: %d", name, n)
		}
	}
	if got := relSinceHref("/equipo/jig", v, st); got != "/equipo/jig/comparar/@10..@14" {
		t.Errorf("enlace: %s", got)
	}
}
