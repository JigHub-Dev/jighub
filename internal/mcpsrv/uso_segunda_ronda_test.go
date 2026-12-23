package mcpsrv

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestBusquedaGuardadaSeCorreEntreProyectos(t *testing.T) {
	var seen []string
	s := restoSession(`{"views":[{"id":"v1","name":"Sin responder","query":"is:open sin:respuesta"}],"data":[{"number":3,"title":"No arranca","state":"open","org":"a","project":"b","author":{"handle":"ana"}}]}`, &seen)
	out, err := s.issueFilters(context.Background(), issueFiltersInput{Action: "run", ID: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /api/v1/user/issue-views", "GET /api/v1/issues?limit=30&q=is%3Aopen+sin%3Arespuesta"}
	if !slices.Equal(seen, want) || !strings.Contains(out, "a/b#3") {
		t.Errorf("pidió %v; contestó %q", seen, out)
	}
	if _, err := s.issueFilters(context.Background(), issueFiltersInput{Action: "run", ID: "otra"}); err == nil {
		t.Error("una búsqueda que no existe no se corre")
	}
}

func TestRestaurarDeLaPapeleraDiceQueVolvio(t *testing.T) {
	var seen []string
	s := restoSession(`{"id":"x","kind":"label","name":"bug"}`, &seen)
	out, err := s.projectTrash(context.Background(), projectTrashInput{Project: "a/b", Action: "restore", ID: "x"})
	if err != nil || !strings.Contains(out, "etiqueta") || !strings.Contains(out, "bug") {
		t.Errorf("contestó %q %v", out, err)
	}
}
