package web

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/releases"
	"jighub/internal/web/vistas/vcodigo"
)

func TestVersionesDeTroncos(t *testing.T) {
	rel := func(trunk string, tx, base uint64) releases.Release {
		return releases.Release{ID: uuid.New(), Trunk: trunk, Tx: tx, BaseTx: base}
	}
	v100, patch, v110 := rel("principal", 2, 0), rel("v1", 3, 2), rel("principal", 4, 0)
	if !relAfter(patch, v100) || !relAfter(v110, patch) || relAfter(v100, patch) {
		t.Error("el orden va por el @N de principal del que sale cada una")
	}
	if !relOlder(v100, patch) || relOlder(v110, patch) || !relOlder(patch, v110) || relOlder(patch, v100) {
		t.Error("desde qué versiones se generan las notas")
	}
	// Una versión guardada antes de que hubiera troncos no dice ninguno: es de principal.
	old := rel("", 1, 0)
	if !relOlder(old, v100) || vcodigo.RelTxHref("/e/p", old.Trunk, old.Tx) != "/e/p/cambio/1" {
		t.Error("una versión sin tronco")
	}
	if got := vcodigo.RelTxHref("/e/p", "v1", 3); got != "/e/p/comparar/v1@2..3" {
		t.Errorf("enlace de un cambio del tronco: %s", got)
	}
	if vcodigo.RelAutoKey("", 4) != "4" || vcodigo.RelAutoKey("v1", 4) != "v1@4" {
		t.Error("la marca del borrador de notas lleva su tronco")
	}
}
