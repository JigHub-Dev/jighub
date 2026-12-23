package api

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/analysis"
)

func TestRangoDeAnalisis(t *testing.T) {
	for raw, want := range map[string]bool{"@1..@3": true, "0..2": true, "@3..@3": false, "@4..@2": false, "@1": false, "a..b": false, "": false} {
		if _, _, ok := parseAnalysisRange(raw); ok != want {
			t.Errorf("%q: %v", raw, ok)
		}
	}
	old, inside, newer, after, cover := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	all := []analysis.Report{
		{ID: after, Kind: "sarif", Tool: "vet", Tx: 9},
		{ID: newer, Kind: "sarif", Tool: "vet", Tx: 5},
		{ID: inside, Kind: "sarif", Tool: "vet", Tx: 4},
		{ID: old, Kind: "sarif", Tool: "vet", Tx: 2},
		{ID: cover, Kind: "coverage", Tool: "go", Tx: 4},
	}
	// Solo el más alto de (2, 5]; el de @2 es de antes del rango y el de @9, de después.
	if got := reportsInRange(all, "sarif", "", 2, 5); !slices.Equal(got, []uuid.UUID{newer}) {
		t.Errorf("%v", got)
	}
	if got := reportsInRange(all, "sarif", "otra", 0, 9); len(got) != 0 {
		t.Errorf("otra herramienta: %v", got)
	}
}
