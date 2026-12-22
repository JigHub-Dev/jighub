package symbols_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// El porqué de una definición mira la autoría de sus líneas: hace falta saber dónde acaba.
func TestExtentPorLenguaje(t *testing.T) {
	for _, c := range []struct {
		lang      string
		src       string
		line, end int
	}{
		{symbols.Go, "package a\n\nfunc A() {\n\tx := \"}\"\n\t_ = x\n}\n\ntype T struct {\n\tn int\n}\n", 3, 6},
		{symbols.Go, "package a\n\nfunc A() {\n}\n\ntype T struct {\n\tn int\n}\n", 6, 8},
		{symbols.TypeScript, "export function f(a: { b: number }) {\n  return a.b\n}\nconst x = 1;\n", 1, 3},
		{symbols.TypeScript, "export function f(a: { b: number }) {\n  return a.b\n}\nconst x = 1;\n", 4, 4},
		{symbols.Python, "def f(a,\n      b):\n    x = 1\n\n    return x\n\ny = 2\n", 1, 5},
		{symbols.Rust, "fn f<T>(x: T)\nwhere\n    T: Copy,\n{\n    x;\n}\nstruct S;\n", 1, 6},
		{symbols.Rust, "struct S;\nfn g() {}\n", 1, 1},
		{symbols.Go, "package a\n", 40, 40}, // fuera del archivo: se queda en la línea
	} {
		if got := symbols.Extent(c.lang, []byte(c.src), c.line); got != c.end {
			t.Errorf("%s línea %d de %q: acaba en %d, quería %d", c.lang, c.line, c.src, got, c.end)
		}
	}
}

// Las candidatas se ordenan por cercanía y salen todas.
func TestRankNoDescartaCandidatas(t *testing.T) {
	def := func(path, lang string) symbols.Def {
		return symbols.Def{Path: path, Name: "f", Lang: lang}
	}
	defs := []symbols.Def{def("b/y.py", symbols.Python), def("b/z.go", symbols.Go), def("a/v.go", symbols.Go), def("a/x.go", symbols.Go)}
	symbols.Rank(defs, "a/x.go")
	got := []string{}
	for _, d := range defs {
		got = append(got, d.Path)
	}
	if want := []string{"a/x.go", "a/v.go", "b/z.go", "b/y.py"}; !slices.Equal(got, want) {
		t.Fatalf("%v, quería %v", got, want)
	}
}

// Lo que no entra por el tope del proyecto, y lo indexado en parte, se cuenta para decirlo.
func TestCoberturaCuentaTopesYRecortes(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	touches, err := json.Marshal([]map[string]any{{"path": "a.go", "op": "add", "size": 20}, {"path": "b.go", "op": "add", "size": 20},
		{"path": "c.go", "op": "add", "size": 20}, {"path": "README.md", "op": "add", "size": 20}})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: touches}); err != nil {
		t.Fatal(err)
	}
	s := &symbols.Service{Q: q}
	symbols.SetLimits(2, 0)
	defer symbols.SetLimits(0, 0)
	cover := func(want symbols.Coverage) {
		t.Helper()
		got, err := s.CoverageAt(ctx, p, 1)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("cobertura %+v, quería %+v", got, want)
		}
	}
	cover(symbols.Coverage{Files: 3, Missing: 2, Over: 1})
	missing, err := s.Missing(ctx, p, 1, 10)
	if err != nil || len(missing) != 2 || missing[1].Path != "b.go" {
		t.Fatalf("faltan: %+v %v", missing, err)
	}
	var many strings.Builder
	many.WriteString("package a\n")
	for i := range 5001 {
		fmt.Fprintf(&many, "func F%d() {}\n", i)
	}
	if err := s.IndexContent(ctx, p, "a.go", 1, []byte(many.String())); err != nil {
		t.Fatal(err)
	}
	if err := s.IndexContent(ctx, p, "b.go", 1, []byte("package a\xff")); err != nil {
		t.Fatal(err)
	}
	cover(symbols.Coverage{Files: 3, Over: 1, Skipped: 1, Cut: 1})
}
