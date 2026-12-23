package symbols

import (
	"fmt"
	"strings"
	"testing"
)

// Una directiva `//line` sin columna deja Column en 0: la columna se calculaba con un corte [:-1] y tumbaba al que indexaba.
// Además, las líneas tienen que ser las del archivo y no las que diga la directiva.
func TestLineDirectiveDoesNotMoveSymbols(t *testing.T) {
	src := []byte("package p\n\n//line otro.y:90000\nfunc F() {\n}\n\ntype T struct{}\n\nfunc (t T) M() { t.M() }\n")
	got := Extract(Go, src)
	if len(got) != 3 || got[0].Name != "F" || got[0].Line != 4 || got[0].Col != 6 {
		t.Fatalf("símbolos: %+v", got)
	}
	if end := Extent(Go, src, 4); end != 5 {
		t.Fatalf("Extent = %d, se esperaba 5", end)
	}
	if _, ok := ReceiverAt(Go, src, 9, "M"); !ok {
		t.Fatal("ReceiverAt no encontró la llamada en su línea")
	}
	ResolveImports("a.go", []byte("package p\n//line x:1000000\nimport \"a/b\"\n"), Tree{
		Stat: func(string) string { return "" },
		Read: func(string) []byte { return nil },
	})
}

// Extender contesta lo mismo que Extent, también al preguntar dos veces.
func TestExtenderMatchesExtent(t *testing.T) {
	for lang, src := range map[string]string{
		Go:     "package p\nfunc A() {\n\tx()\n}\nvar b, c = 1,\n\t2\n",
		Python: "def a():\n    pass\n\ndef b():\n    pass\n",
		Rust:   "fn a() {\n    b();\n}\nstruct S;\n",
	} {
		extent := Extender(lang, []byte(src))
		for line := -1; line < 9; line++ {
			want := Extent(lang, []byte(src), line)
			if got, again := extent(line), extent(line); got != want || again != want {
				t.Errorf("%s línea %d: %d y %d, se esperaba %d", lang, line, got, again, want)
			}
		}
	}
}

// Una importación que nombra cientos de miles de cosas y cientos de definiciones: antes se partía la lista entera en cada
// comparación al ordenar.
func TestRankWithHugeImport(t *testing.T) {
	var b strings.Builder
	for range 250 {
		b.WriteString("import {" + strings.Repeat("a,", 1500) + "x} from './m'\n")
	}
	imports := fromImports("a.js", []byte(b.String()))
	defs := make([]Def, 300)
	for i := range defs {
		defs[i] = Def{Name: "x", Lang: JavaScript, Path: "m.js", Line: i + 1}
	}
	rankImports(defs, "a.js", imports)
	if defs[0].Line != 1 {
		t.Fatalf("el orden no es estable: %+v", defs[0])
	}
}

var hostileSeeds = []string{
	"",
	"\x00\xff{{{{",
	"package p\n//line :1\nfunc f(){}\n",
	"package p\n/*line a:9999999:9999*/ type T int\n",
	"class A {\n" + strings.Repeat("{", 200) + strings.Repeat("}", 200),
	strings.Repeat("typedef struct {\n", 20) + strings.Repeat("} x;", 20),
	"r" + strings.Repeat("#", 500) + "\"",
	"'\\", `@"`, `"""`, "/*/*/*", "=begin\n", "import x from 'y'\nfrom .. import z\n",
	"use a::{b::{c::{d}}};\ndef f(\n\nclass <<self\n",
}

func FuzzParsers(f *testing.F) {
	for i, s := range hostileSeeds {
		f.Add(s, uint8(i), 1)
	}
	f.Fuzz(func(t *testing.T, src string, pick uint8, line int) {
		if len(src) > 1<<16 {
			return
		}
		lang := Langs[int(pick)%len(Langs)]
		data := []byte(src)
		for _, s := range Extract(lang, data) {
			if s.Line < 1 || s.Col < 1 {
				t.Fatalf("%s: posición imposible %+v", lang, s)
			}
		}
		WordsIn(lang, data)
		Extent(lang, data, line)
		ReceiverAt(lang, data, line, "f")
		OccurrencesIn(lang, data, "x")
		importKeys(lang, data)
		from := fmt.Sprintf("d/a%s", extOf(lang))
		fromImports(from, data)
		ResolveImports(from, data, Tree{
			Stat: func(string) string { return StatFile },
			Read: func(string) []byte { return data },
		})
		Skip(from, data)
	})
}

func extOf(lang string) string {
	for _, e := range Extensions() {
		if LangOf("x"+e) == lang {
			return e
		}
	}
	return ""
}
