package deps

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Primero lo usado; el ciclo sale junto y marcado; con from, solo lo que alcanza el cambio.
func TestOrdenDeEntrada(t *testing.T) {
	edges := []MapEdge{
		{From: "app", To: "lib"}, {From: "app", To: "api"}, {From: "api", To: "lib"}, {From: "web", To: "otra"},
		{From: "a", To: "b"}, {From: "b", To: "a"}, {From: "c", To: "a"},
	}
	want := []MapStep{
		{Level: 0, Projects: []string{"lib", "otra"}},
		{Level: 0, Projects: []string{"a", "b"}, Cycle: true},
		{Level: 1, Projects: []string{"api", "c", "web"}},
		{Level: 2, Projects: []string{"app"}},
	}
	if got := Order(edges, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	want = []MapStep{{Level: 0, Projects: []string{"api"}}, {Level: 1, Projects: []string{"app"}}}
	if got := Order(edges, []string{"api"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("desde api: %+v", got)
	}
	if got := Order(edges, []string{"sola"}); !reflect.DeepEqual(got, []MapStep{{Level: 0, Projects: []string{"sola"}}}) {
		t.Fatalf("sin relaciones: %+v", got)
	}
}

// Las importaciones, sin lo que está en comentarios o cadenas.
func TestImportacionesDelMapa(t *testing.T) {
	for _, c := range []struct {
		file, src  string
		want, nots []string
	}{
		{"a.go", "package a\nimport (\n\t\"example.com/lib/x\"\n)\n// import \"no.com/no\"\n", []string{"example.com/lib/x"}, []string{"no.com/no"}},
		{"a.ts", "import {a} from \"@acme/ui\"\nconst b = require('otro/sub')\nawait import(\"perezoso\")\n// import x from \"no\"\n", []string{"@acme/ui", "otro/sub", "perezoso"}, []string{"no"}},
		{"a.py", "from mi_lib.x import y\nimport os, otra as o\n# import no\n", []string{"mi_lib.x", "os", "otra"}, []string{"no"}},
		{"a.rs", "use mi_caja::Cosa;\n// use no::x;\nfn f() { suelta::f() }\n", []string{"mi_caja", "suelta"}, []string{"no"}},
	} {
		got := importsOf(c.file, []byte(c.src))
		for _, w := range c.want {
			if !slices.Contains(got, w) {
				t.Errorf("%s: falta %q en %q", c.file, w, got)
			}
		}
		for _, n := range c.nots {
			if slices.Contains(got, n) {
				t.Errorf("%s: sobra %q en %q", c.file, n, got)
			}
		}
	}
	for _, c := range []struct {
		eco, name, spec string
		yes             bool
	}{
		{"Go", "example.com/lib", "example.com/lib/x", true},
		{"Go", "example.com/lib", "example.com/libro", false},
		{"npm", "@acme/ui", "@acme/ui/boton", true},
		{"PyPI", "mi-lib", "mi_lib.x", true},
		{"crates.io", "mi-caja", "mi_caja", true},
		{"Maven", "a:b", "a", false},
	} {
		if got := importsPackage(c.eco, c.name, c.spec); got != c.yes {
			t.Errorf("%s %s %s: %v", c.eco, c.name, c.spec, got)
		}
	}
}

// Solo lo que proyectos distintos piden de forma distinta; las rutas del árbol no son versiones.
func TestVersionesDistintas(t *testing.T) {
	members := []MapMember{{Name: "a"}, {Name: "b"}}
	decl := func(name, spec string) Declared {
		return Declared{Ecosystem: "npm", Name: name, Declaration: Declaration{Manifest: "package.json", Spec: spec}}
	}
	got, more := divergences(members, [][]Declared{
		{decl("distinta", "^1"), decl("igual", "^2"), decl("local", "workspace:*"), decl("sola", "1")},
		{decl("distinta", "^2"), decl("igual", "^2"), decl("local", "1.0.0")},
	})
	var names []string
	for _, d := range got {
		names = append(names, d.Name)
	}
	if more || strings.Join(names, " ") != "distinta" || len(got[0].Uses) != 2 {
		t.Fatalf("%v %+v", more, got)
	}
}
