package analysis

import (
	"strings"
	"testing"
)

func TestUmbralLimpio(t *testing.T) {
	got, err := Threshold{Kind: ThresholdFindings, Tool: " lint\n"}.Clean()
	if err != nil || got.Level != "error" || got.Tool != "lint" {
		t.Fatalf("Clean = %+v, %v", got, err)
	}
	for _, bad := range []Threshold{
		{Kind: "otra"}, {Kind: ThresholdFindings, Level: "none"}, {Kind: ThresholdFindings, Min: 10},
		{Kind: ThresholdCoverage}, {Kind: ThresholdCoverage, Min: 101}, {Kind: ThresholdCoverage, Min: 50, Level: "error"},
	} {
		if _, err := bad.Clean(); err != ErrThreshold {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestUmbralLoQueNoPuedeUnAgente(t *testing.T) {
	warn := Threshold{Kind: ThresholdFindings, Level: "warning"}
	for _, c := range []struct {
		old     Threshold
		found   bool
		next    Threshold
		refused bool
	}{
		{Threshold{}, false, warn, false},
		{Threshold{}, false, Threshold{Kind: ThresholdFindings, Level: "error", Blocks: true}, true},
		{warn, true, Threshold{Kind: ThresholdFindings, Level: "note"}, false},
		{warn, true, Threshold{Kind: ThresholdFindings, Level: "error"}, true},
		{Threshold{Kind: ThresholdCoverage, Min: 80}, true, Threshold{Kind: ThresholdCoverage, Min: 70}, true},
		{Threshold{Kind: ThresholdCoverage, Min: 80, Blocks: true}, true, Threshold{Kind: ThresholdCoverage, Min: 90}, true},
	} {
		if got := thresholdRefusal(c.old, c.found, c.next) != ""; got != c.refused {
			t.Errorf("%+v -> %+v: negado = %v", c.old, c.next, got)
		}
	}
}

func TestUmbralResultadosNuevos(t *testing.T) {
	r := ProposalReport{Findings: []Result{{Rank: 0, Fingerprint: "viejo"}, {Rank: 1, Fingerprint: "nuevo"}, {Rank: 2, Fingerprint: "aviso"}}, Results: 3}
	if n, cut := newAtLevel(r, map[string]bool{"viejo": true}, findingRank["error"]); n != 1 || cut {
		t.Errorf("error: %d, %v", n, cut)
	}
	if n, _ := newAtLevel(r, nil, findingRank["warning"]); n != 3 {
		t.Errorf("warning: %d", n)
	}
	full := ProposalReport{Findings: []Result{{Rank: 1, Fingerprint: "viejo"}}, Results: MaxProposalFindings, Omitted: 1}
	if n, cut := newAtLevel(full, map[string]bool{"viejo": true}, 1); n != 0 || !cut {
		t.Errorf("informe lleno: %d, %v", n, cut)
	}
}

func TestUmbralCoberturaDeLoCambiado(t *testing.T) {
	th := Threshold{Kind: ThresholdCoverage, Min: 75}
	report := func(hit, miss []int32) ProposalReport {
		return ProposalReport{Kind: KindCoverage, Measured: true, Added: map[string][]int32{"a.go": {10, 13}},
			Files: []FileCover{{Path: "a.go", Hit: hit, Miss: miss}}}
	}
	// Dos de las cuatro cambiadas; lo cubierto fuera de ellas no cuenta.
	if got := judgeChanged(th, []ProposalReport{report([]int32{1, 11}, []int32{12, 30})}); got.State != ThresholdFail || !strings.Contains(got.Detail, "2 de 4") {
		t.Errorf("un informe: %+v", got)
	}
	// Otro informe cubre la 12: tres de cuatro.
	got := judgeChanged(th, []ProposalReport{report([]int32{10, 11}, []int32{12, 13}), report([]int32{12, 12}, []int32{10, 11, 13, 13})})
	if got.State != ThresholdPass || !strings.Contains(got.Detail, "3 de 4") {
		t.Errorf("dos informes: %+v", got)
	}
	if got := judgeChanged(th, []ProposalReport{report([]int32{1, 2}, nil)}); got.State != ThresholdPass {
		t.Errorf("nada medible: %+v", got)
	}
	if got := judgeChanged(th, []ProposalReport{{Kind: KindCoverage}}); got.State != ThresholdPending {
		t.Errorf("sin líneas cambiadas: %+v", got)
	}
}

func TestUmbralQueBloquea(t *testing.T) {
	signal := ThresholdResult{Threshold{Kind: ThresholdCoverage, Min: 80}, ThresholdFail, "x"}
	blocking := ThresholdResult{Threshold{Kind: ThresholdFindings, Level: "error", Blocks: true}, ThresholdPending, "falta."}
	if why := Holds([]ThresholdResult{signal}); why != "" {
		t.Errorf("la señal no bloquea: %q", why)
	}
	if why := Holds([]ThresholdResult{signal, blocking}); !strings.Contains(why, "falta.") {
		t.Errorf("sin informe no se une: %q", why)
	}
	if n := Failing([]ThresholdResult{signal, blocking}); n != 1 {
		t.Errorf("Failing = %d", n)
	}
}
