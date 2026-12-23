package mcpsrv

import (
	"context"
	"slices"
	"testing"
)

func TestAvisosDeDependenciasFiltradosPorMCP(t *testing.T) {
	var seen []string
	s := restoSession(`{"computed":true,"tx":4,"data":[]}`, &seen)
	if _, err := s.dependencies(context.Background(), depsInput{Project: "a/b", Severity: "high", Path: "go.mod"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/projects/a/b/dependencies/status",
		"GET /api/v1/projects/a/b/dependencies/alerts?file=go.mod&limit=30&severity=high"}
	if !slices.Equal(seen, want) {
		t.Errorf("pidió %v", seen)
	}
}
