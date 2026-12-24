package parte

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// Cada proyecto se lee por su cuenta: al juntar se conserva el orden de los proyectos y no se pierde nada de lo de antes.
func TestMerge(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	all := Report{Needs: []Pending{{Project: "cuenta"}}}
	all.merge(Report{Needs: []Pending{{Project: "o/a"}}, Projects: []Project{{Name: "o/a"}}, ProjectIDs: map[string]uuid.UUID{"o/a": a}})
	all.merge(Report{Stuck: []Pending{{Project: "o/b"}}, Quiet: []string{"o/b"}, ProjectIDs: map[string]uuid.UUID{"o/b": b}})
	got := []string{}
	for _, p := range all.Needs {
		got = append(got, p.Project)
	}
	if !slices.Equal(got, []string{"cuenta", "o/a"}) {
		t.Fatalf("lo pendiente queda %v", got)
	}
	if len(all.Stuck) != 1 || len(all.Projects) != 1 || !slices.Equal(all.Quiet, []string{"o/b"}) {
		t.Fatalf("faltan cosas: %+v", all)
	}
	if all.ProjectIDs["o/a"] != a || all.ProjectIDs["o/b"] != b {
		t.Fatalf("faltan proyectos: %v", all.ProjectIDs)
	}
}
