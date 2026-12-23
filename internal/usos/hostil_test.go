package usos

import (
	"strings"
	"testing"

	"jighub/internal/symbols"
)

func TestLineCounter(t *testing.T) {
	src := "a\nb\n\nc\n"
	line := lineCounter(src)
	for _, c := range [][2]int{{0, 1}, {2, 2}, {5, 4}, {2, 2}, {-3, 1}, {99, 5}, {4, 3}} {
		if got := line(c[0]); got != c[1] {
			t.Errorf("byte %d: línea %d, se esperaba %d", c[0], got, c[1])
		}
	}
}

// `a::a::…::{x,x,…}` multiplicaba los tramos del camino común por los elementos de las llaves: gigas de memoria.
func TestRustUseWithLongPathAndManyItems(t *testing.T) {
	src := "use " + strings.Repeat("a::", 50_000) + "{" + strings.Repeat("x,", 50_000) + "};\n"
	if got := rustUseTrees(src); len(got) != 0 {
		t.Fatalf("un camino de 50.000 tramos no se sigue: %d", len(got))
	}
	got := rustUseTrees("use a::{" + strings.Repeat("x,", 50_000) + "};\n")
	if len(got) != maxRustUses {
		t.Fatalf("%d sentencias, se esperaban %d", len(got), maxRustUses)
	}
}

// Importaciones repetidas cientos de veces: cada una volvía a recorrer el archivo.
func TestRepeatedImportsAreSearchedOnce(t *testing.T) {
	f := newFound("")
	calls := 0
	for range 1000 {
		f.search("k", func() []int { calls++; return []int{1} })
	}
	if calls != 1 {
		t.Fatalf("se buscó %d veces", calls)
	}
	for i := range 2 * maxSearches {
		f.search(strings.Repeat("x", i+1), func() []int { calls++; return nil })
	}
	if calls != maxSearches {
		t.Fatalf("%d búsquedas, el tope es %d", calls, maxSearches)
	}
}

func TestPyItemsAreCapped(t *testing.T) {
	if got := pyItems(strings.Repeat("a, ", 100_000)); len(got) != maxImportsRead {
		t.Fatalf("%d elementos", len(got))
	}
}

func TestPackageEntriesAreCapped(t *testing.T) {
	src := `{"name":"p","exports":{".":{` + strings.Repeat(`"c":"./x",`, 10) + `"d":["no"]`
	for i := range 500 {
		src += `,"k` + strings.Repeat("k", i%7) + strings.Repeat("z", i/7) + `":"./y"`
	}
	if got := parsePackageJSON("package.json", src+`}}}`); len(got.Entries) > maxEntries {
		t.Fatalf("%d entradas", len(got.Entries))
	}
}

func FuzzImports(f *testing.F) {
	for i, s := range []string{
		"use a::{b::{c, d as e}, self::*};\nfn f() { e(); }",
		"from a import (b,\n c as d)\nimport e, f as g\n",
		"import x, {y as z} from 'p'\nconst {a: b} = require(\"q\")\nexport * from './r'\n",
		"import a.b.C\nimport static a.B.*\npackage p\n",
		"using static A.B; using C = D.E; global using F;\nnamespace G;\n",
		"use A\\B\\{C, D as E};\nnamespace F;\n",
		"#include <a/b.h>\n#include \"c.h\"\nusing namespace d;\n",
		"require 'a/b'\nA::B.new\n",
		"import class A.B\n@testable import C\n",
		"//line :1\npackage p\nimport . \"q\"\n",
		"<!-- /* \"\n templ x() { @q.X() }",
		`{"compilerOptions":{"paths":{"*":["node_modules/*"]}},"extends":["./a",],/*`,
	} {
		f.Add(s, uint8(i))
	}
	names := []string{"a.rs", "a.py", "a.ts", "a.java", "a.cs", "a.php", "a.cpp", "a.rb", "a.swift", "a.go", "a.templ", "a.kt"}
	f.Fuzz(func(t *testing.T, src string, pick uint8) {
		if len(src) > 1<<16 {
			return
		}
		file := names[int(pick)%len(names)]
		External(file, src)
		for _, name := range External(file, src) {
			if !symbols.ValidName(name) {
				t.Fatalf("nombre imposible %q", name)
			}
		}
		brought(familyOf(file), src, "a")
		defaultImports(file, src, "a")
		defaultExport(file, src)
		unalias(file, src, []tsAlias{{from: "*", to: strings.Repeat("p", 200) + "*"}})
		includesOf(file, src)
		parseCargo("Cargo.toml", src)
		parseGoMod("go.mod", src)
		parsePackageJSON("package.json", src)
		packageAliases(map[string][]string{src: {"./node_modules/" + src}})
		symbols.JSONC(src)
		pieces(file, []byte(src))
		jvmImports(src)
		phpUseStatements(src)
		rustUseTrees(src)
		templMask(src)
	})
}
