package symbols

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// memSource es un proyecto en memoria: el índice sale de Extract, como el de verdad.
func memSource(files map[string]string) CallSource {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return CallSource{
		Complete: true,
		Defs: func(_ context.Context, name string, limit int) ([]Def, error) {
			var out []Def
			for _, p := range paths {
				for _, s := range Extract(LangOf(p), []byte(files[p])) {
					if s.Name == name && len(out) < limit {
						out = append(out, Def{Name: s.Name, Kind: s.Kind, Lang: LangOf(p), Path: p, Line: s.Line, Col: s.Col, Scope: s.Scope, Sig: s.Sig})
					}
				}
			}
			return out, nil
		},
		Files: func(_ context.Context, name string, limit int) ([]RefFile, error) {
			var out []RefFile
			for _, p := range paths {
				if strings.Contains(files[p], name) && len(out) < limit {
					out = append(out, RefFile{Path: p, Lang: LangOf(p)})
				}
			}
			return out, nil
		},
		Read: func(_ context.Context, file string, _ uint64) ([]byte, error) { return []byte(files[file]), nil },
	}
}

// entries resume cada entrada como «ruta nombre certeza líneas».
func entries(g CallGraph) []string {
	var out []string
	for _, e := range g.Entries {
		var lines []string
		for _, s := range e.Sites {
			lines = append(lines, strconv.Itoa(s.Line))
		}
		name := e.Def.Name
		if e.Def.Scope != "" {
			name = e.Def.Scope + "." + name
		}
		out = append(out, e.Def.Path+" "+name+" "+e.Certainty+" "+strings.Join(lines, ","))
	}
	sort.Strings(out)
	return out
}

func TestCallHierarchyGo(t *testing.T) {
	src := memSource(map[string]string{
		"a/a.go": `package a

import (
	"strings"

	"x/proyecto/b"
)

type R struct{}

func (r *R) Abrir() { r.Cerrar() }

func (r *R) Cerrar() {}

func Sumar() int {
	strings.Repeat("Sumar(", 2) // Sumar() en un comentario no cuenta
	b.Guardar()
	return len("") + Sumar()
}

func tapada() {
	Sumar := func() int { return 0 }
	Sumar()
}

func usa(r *R, v interface{ Cerrar() }) {
	r.Abrir()
	v.Cerrar()
	Sumar()
}
`,
		"b/b.go": "package b\n\nfunc Guardar() {}\n\nfunc Sumar() {}\n",
	})
	for _, c := range []struct {
		q    CallQuery
		want []string
	}{
		{CallQuery{Name: "Sumar", Path: "a/a.go"}, []string{"a/a.go Sumar sure 18", "a/a.go usa sure 29"}},
		{CallQuery{Name: "Sumar", Path: "b/b.go"}, nil},
		{CallQuery{Name: "Guardar"}, []string{"a/a.go Sumar sure 17"}},
		{CallQuery{Name: "Abrir"}, []string{"a/a.go usa sure 27"}},
		{CallQuery{Name: "Cerrar"}, []string{"a/a.go R.Abrir sure 11", "a/a.go usa possible 28"}},
		{CallQuery{Name: "usa", Callees: true}, []string{"a/a.go R.Abrir sure 27", "a/a.go R.Cerrar possible 28", "a/a.go Sumar sure 29"}},
		{CallQuery{Name: "Sumar", Path: "a/a.go", Callees: true}, []string{"a/a.go Sumar sure 18", "b/b.go Guardar sure 17"}},
	} {
		g, err := Calls(context.Background(), src, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := entries(g); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %q, quería %q", c.q, got, c.want)
		}
	}
	g, _ := Calls(context.Background(), src, CallQuery{Name: "Sumar"})
	if g.Target != nil || len(g.Candidates) != 2 {
		t.Errorf("con dos definiciones no se elige: %+v", g)
	}
	for _, e := range g.Entries {
		if e.Certainty != MatchPossible {
			t.Errorf("sin elegir definición nada es seguro: %+v", e)
		}
	}
	g, _ = Calls(context.Background(), src, CallQuery{Name: "Sumar", Path: "a/a.go", Callees: true})
	if !slices.Contains(g.Outside, "strings.Repeat") || slices.Contains(g.Outside, "len") {
		t.Errorf("de fuera: %q", g.Outside)
	}
	// Con el índice a medias, que haya una sola definición no asegura nada entre archivos.
	half := src
	half.Complete = false
	g, _ = Calls(context.Background(), half, CallQuery{Name: "Guardar"})
	if len(g.Entries) != 1 || g.Entries[0].Certainty != MatchPossible {
		t.Errorf("índice a medias: %+v", g.Entries)
	}
}

func TestCallHierarchyOtrosLenguajes(t *testing.T) {
	src := memSource(map[string]string{
		"web/util.ts": "export function formatear(x: number) {\n  return x\n}\n",
		"web/vista.ts": `import { formatear } from './util'

const pintar = () => {
  // formatear() en un comentario
  return formatear(1) + "formatear(2)"
}
`,
		"web/otra.ts": "function f() {\n  formatear(3)\n}\n",
		"py/repo.py":  "class Repo:\n    def buscar(self):\n        return 1\n\n    def todo(self):\n        return self.buscar()\n",
		"py/uso.py":   "def f(x):\n    x.buscar()\n\n\ndef g():\n    r = Repo()\n    r.buscar()\n",
		"rs/a.rs":     "fn medir() {}\n\nfn main() {\n    medir();\n}\n",
	})
	for _, c := range []struct {
		q    CallQuery
		want []string
	}{
		{CallQuery{Name: "formatear"}, []string{"web/otra.ts f possible 2", "web/vista.ts pintar sure 5"}},
		{CallQuery{Name: "buscar"}, []string{"py/repo.py Repo.todo sure 6", "py/uso.py f possible 2", "py/uso.py g possible 7"}},
		{CallQuery{Name: "medir"}, []string{"rs/a.rs main sure 4"}},
		{CallQuery{Name: "pintar", Callees: true}, []string{"web/util.ts formatear sure 5"}},
	} {
		g, err := Calls(context.Background(), src, c.q)
		if err != nil {
			t.Fatal(err)
		}
		if got := entries(g); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %q, quería %q", c.q, got, c.want)
		}
	}
}

// Una entrada hostil no revienta, y lo que se devuelve no crece con ella.
func TestCallsInHostile(t *testing.T) {
	all := func(string) bool { return true }
	for _, lang := range []string{Go, TypeScript, Python, Rust, Shell, Templ, Java} {
		for _, src := range []string{
			strings.Repeat("(", 200_000),
			strings.Repeat("f(", 100_000),
			strings.Repeat("a<", 100_000),
			"func f() {\n" + strings.Repeat("g()\n", 50_000) + "}\n",
			"\x00\xff(((\n::<>().->",
		} {
			got, _ := callsIn(context.Background(), lang, []byte(src), all)
			if len(got.calls) > maxCallsPerFile {
				t.Errorf("%s: %d llamadas", lang, len(got.calls))
			}
		}
	}
}

func TestSources(t *testing.T) {
	src := []byte("package a\n\n// Abrir abre.\n// Dos líneas.\nfunc (r *Repo) Abrir() {\n\tx()\n}\n\nfunc Abrir() {}\n")
	got, more := Sources(Go, src, "Repo.Abrir", 0)
	if more || len(got) != 1 || got[0].Start != 3 || got[0].Line != 5 || got[0].End != 7 || !strings.HasPrefix(got[0].Text, "// Abrir abre.") || !strings.HasSuffix(got[0].Text, "}") {
		t.Errorf("método: %+v", got)
	}
	if got, _ = Sources(Go, src, "Abrir", 0); len(got) != 2 {
		t.Errorf("las dos: %+v", got)
	}
	if got, _ = Sources(Go, src, "Abrir", 9); len(got) != 1 || got[0].Line != 9 {
		t.Errorf("por línea: %+v", got)
	}
	py := []byte("class R:\n    @property\n    def n(self):\n        return 1\n\n    def m(self):\n        pass\n")
	if got, _ = Sources(Python, py, "R.n", 0); len(got) != 1 || got[0].Text != "    @property\n    def n(self):\n        return 1" {
		t.Errorf("python: %+v", got)
	}
	if got, _ = Sources(Go, src, "Nada", 0); got != nil {
		t.Errorf("sin definición: %+v", got)
	}
}
