package licencia

import (
	"context"
	"testing"
)

func TestTodasLasConocidasTienenResumen(t *testing.T) {
	for _, n := range nombres {
		if r, ok := Resume(context.Background(), n.spdx); !ok || len(r.Permite) == 0 || len(r.NoDa) == 0 {
			t.Errorf("sin resumen: %s", n.spdx)
		}
	}
	if _, ok := Resume(context.Background(), "parecida"); ok || len(resumenes) != len(nombres) {
		t.Error("sobran resúmenes")
	}
}
