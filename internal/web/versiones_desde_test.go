package web

import (
	"testing"

	"jighub/internal/releases"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Solo se cuentan los cambios de una versión publicada de principal cuando la punta va por delante.
func TestRelSinceCount(t *testing.T) {
	v := releases.Release{Tag: "v1", Tx: 10, Trunk: "principal"}
	st := &vbase.Status{Tip: 14}
	if n := vcodigo.RelSinceCount(v, st); n != 4 {
		t.Errorf("publicada: %d", n)
	}
	draft, other := v, v
	draft.Draft, other.Trunk = true, "v1"
	for name, c := range map[string]struct {
		r  releases.Release
		st *vbase.Status
	}{"borrador": {draft, st}, "otro tronco": {other, st}, "sin estado": {v, nil}, "en la punta": {v, &vbase.Status{Tip: 10}}} {
		if n := vcodigo.RelSinceCount(c.r, c.st); n != 0 {
			t.Errorf("%s: %d", name, n)
		}
	}
	if got := vcodigo.RelSinceHref("/equipo/jig", v, st); got != "/equipo/jig/comparar/@10..@14" {
		t.Errorf("enlace: %s", got)
	}
}
