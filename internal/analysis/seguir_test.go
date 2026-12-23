package analysis

import "testing"

func TestInformeQueSeDejaAtras(t *testing.T) {
	all := []Report{{Kind: KindCoverage, Tool: "go", Tx: 3}, {Kind: KindCoverage, Tool: "go", Tx: 7}, {Kind: KindCoverage, Tool: "lcov", Tx: 9}}
	if r, ok := previous(all, KindCoverage, "go", "", 8); !ok || r.Tx != 7 {
		t.Errorf("anterior: %+v %v", r, ok)
	}
	if r, ok := previous(all, KindCoverage, "go", "", 7); !ok || r.Tx != 7 {
		t.Errorf("el mismo @N: %+v %v", r, ok)
	}
	if _, ok := previous(all, KindCoverage, "go", "", 5); ok {
		t.Error("con uno posterior no cambia lo vigente")
	}
	if _, ok := previous(all, KindSARIF, "go", "", 8); ok {
		t.Error("sin informe de esa clase")
	}
}

func TestErroresNuevos(t *testing.T) {
	tools := []Tool{
		{Name: "vet", Results: []Result{
			{Rank: 1, Fingerprint: "viejo"}, {Rank: 1, Fingerprint: "nuevo"}, {Rank: 1, Fingerprint: "nuevo"},
			{Rank: 2, Fingerprint: "aviso"}, {Rank: 1, Fingerprint: "descartado"}, {Rank: 0, Security: true, Fingerprint: "grave"},
		}},
		{Name: "sin-anterior", Results: []Result{{Rank: 1, Fingerprint: "x"}}},
	}
	n, tool := newErrors(tools, "", map[string]map[string]bool{"vet": {"viejo": true}}, map[[3]string]bool{{"vet", "", "descartado"}: true})
	if n != 1 || tool != "vet" {
		t.Errorf("newErrors = %d, %q", n, tool)
	}
}

func TestCoberturaQueBaja(t *testing.T) {
	before := Report{LinesCovered: 800, LinesTotal: 1000}
	for covered, want := range map[int64]bool{800: false, 796: false, 795: true, 100: true, 900: false} {
		if got := coverageFell(before, covered, 1000); got != want {
			t.Errorf("%d: %v", covered, got)
		}
	}
	if coverageFell(Report{}, 0, 10) || coverageFell(before, 0, 0) {
		t.Error("sin líneas no hay con qué comparar")
	}
	if got := percent(tenths(2, 3)); got != "66,6 %" {
		t.Errorf("percent = %q", got)
	}
}
