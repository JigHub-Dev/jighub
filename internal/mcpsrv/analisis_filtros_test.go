package mcpsrv

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestResultadosFiltradosPorMCP(t *testing.T) {
	var seen []string
	s := restoSession(`{"data":[{"id":"r1","state":"open","tx":4,"tool":"vet","rule_id":"R","severity":"high","security":true,"path":"a.go","line":3,"message":"m","new":true}]}`, &seen)
	out, err := s.analysisResults(context.Background(), analysisInput{Project: "a/b", Severity: "high", Security: true, Tool: "vet", New: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a.go:3", "de seguridad", "nuevo en su último informe"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	want := []string{"GET /api/v1/projects/a/b/analysis/findings?limit=30&new=true&security=true&severity=high&tool=vet"}
	if !slices.Equal(seen, want) {
		t.Errorf("pidió %v", seen)
	}
}

func TestListaVaciaSinSARIFLoDice(t *testing.T) {
	var seen []string
	s := restoSession(`{"data":[]}`, &seen)
	out, err := s.analysisResults(context.Background(), analysisInput{Project: "a/b"})
	if err != nil || !strings.Contains(out, "no tiene ningún SARIF enviado") {
		t.Fatalf("%v: %s", err, out)
	}
}
