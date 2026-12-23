package proposals

import (
	"strings"
	"testing"
)

func splitPaths(changes []Change) string {
	out := make([]string, len(changes))
	for i, c := range changes {
		out[i] = c.Path
	}
	return strings.Join(out, " ")
}

// Los grupos no se solapan, lo que nadie pide se queda, y las dos mitades de un renombrado van siempre juntas.
func TestRepartoDeArchivosPorGrupos(t *testing.T) {
	changes := []Change{
		{Path: "a.md", Op: "modify"}, {Path: "docs/b.md", Op: "add"}, {Path: "docs/c.md", Op: "add"},
		{Path: "nuevo.go", OldPath: "viejo.go", Op: "rename"}, {Path: "viejo.go", Op: "delete"}, {Path: "z.go", Op: "modify"},
	}
	parts, rest, err := assignGroups(changes, []SplitGroup{{Paths: []string{"docs/"}}, {Paths: []string{"viejo.go", "a.md"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := splitPaths(parts[0]) + " | " + splitPaths(parts[1]) + " | " + splitPaths(rest); got != "docs/b.md docs/c.md | a.md nuevo.go viejo.go | z.go" {
		t.Fatalf("reparto: %s", got)
	}
	if n := len(splitUnits(changes)); n != 5 {
		t.Fatalf("un renombrado es una sola pieza: %d", n)
	}
	for _, c := range []struct {
		groups []SplitGroup
		want   string
	}{
		{[]SplitGroup{{Paths: []string{"docs/"}}, {Paths: []string{"docs/c.md"}}}, "solapar"},
		{[]SplitGroup{{Paths: []string{"nuevo.go"}}, {Paths: []string{"viejo.go"}}}, "solapar"},
		{[]SplitGroup{{Paths: []string{"no.go"}}}, "no está entre los archivos"},
		{[]SplitGroup{{Paths: []string{"doc"}}}, "no está entre los archivos"},
		{[]SplitGroup{{}}, "no dice qué archivos"},
	} {
		if _, _, err := assignGroups(changes, c.groups); !IsUserError(err) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v", c.groups, err)
		}
	}
}
