package licencia

import "testing"

func TestTodasLasConocidasTienenResumen(t *testing.T) {
	for _, n := range nombres {
		if r, ok := Resume(n.spdx); !ok || len(r.Permite) == 0 || len(r.NoDa) == 0 {
			t.Errorf("sin resumen: %s", n.spdx)
		}
	}
	if _, ok := Resume("parecida"); ok || len(resumenes) != len(nombres) {
		t.Error("sobran resúmenes")
	}
}
