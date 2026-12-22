package boards

import (
	"testing"
	"time"

	"jighub/internal/issues"
	"jighub/internal/labels"
)

func TestFiltroDeTableroConCalificadores(t *testing.T) {
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	it := Item{Title: "uno", State: "open", Author: "ana", Milestone: "v1", CreatedAt: created, UpdatedAt: created,
		Labels: []labels.Label{{Name: "bug"}}, Assignees: []issues.Assignee{{Name: "robot", Kind: "agent"}}}
	for q, want := range map[string]bool{
		"etiqueta:bug,ui": true, "etiqueta:ui,docs": false, "autor:ana,luis": true, "-autor:ana": false,
		"asignado:robot,luis": true, "-asignado:robot": false, "-hito:v1": false, "-hito:v2": true,
		"creado:2026-12-10": true, "creado:>2026-12-10": false, "cerrado:>2026-01-01": false,
	} {
		if got := ParseFilter(q, nil).Match(&Data{}, it, created); got != want {
			t.Errorf("%q = %v", q, got)
		}
		if ParseFilter(q, nil).Empty() {
			t.Errorf("%q: cuenta como filtro vacío", q)
		}
	}
	draft := Item{Draft: true, Title: "borrador"}
	for _, q := range []string{"autor:ana,luis", "creado:>2026-01-01", "etiqueta:a,b"} {
		if ParseFilter(q, nil).Match(&Data{}, draft, created) {
			t.Errorf("%q: un borrador no lo cumple", q)
		}
	}
	mine := ParseFilter("asignado:yo,luis", nil).ResolveMe("robot")
	if !mine.Match(&Data{}, it, created) {
		t.Error("`yo` en una lista no se resolvió")
	}
}
