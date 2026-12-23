package web

import "testing"

func TestRangoEntreTroncos(t *testing.T) {
	for in, want := range map[string][2]crossPoint{
		"v1@3..v2@5":          {{"v1", 3}, {"v2", 5}},
		"@70..v1@12":          {{"", 70}, {"v1", 12}},
		"v1@12..principal@80": {{"v1", 12}, {"", 80}},
		"propuesta~3@1..v1@2": {{"propuesta/3", 1}, {"v1", 2}},
	} {
		a, b, ok := parseCrossRange(in)
		if !ok || a != want[0] || b != want[1] {
			t.Errorf("%q: %+v %+v %v", in, a, b, ok)
		}
		if got := crossSeg(a, b); got != in {
			t.Errorf("crossSeg de %q: %q", in, got)
		}
	}
	// Los rangos de un solo tronco siguen siendo de parseRangeT.
	for _, in := range []string{"@1..@3", "v1@1..3", "v1@0..v2@3", "v1@3..v2@0", "1..3", "v1@3..V2@4"} {
		if _, _, ok := parseCrossRange(in); ok {
			t.Errorf("%q no es un rango entre troncos", in)
		}
	}
}
