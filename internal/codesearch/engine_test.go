package codesearch

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func mustCompile(t *testing.T, o Options) *Matcher {
	t.Helper()
	m, err := Compile(o)
	if err != nil {
		t.Fatalf("Compile(%+v): %v", o, err)
	}
	return m
}

func TestCompileLiteralEscapesRegexSyntax(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "a.b(c)", CaseSensitive: true})
	if !m.Re.MatchString("xx a.b(c) yy") || m.Re.MatchString("axb(c)") {
		t.Fatal("un literal no debe interpretarse como expresión regular")
	}
}

func TestCompileCaseAndWord(t *testing.T) {
	ci := mustCompile(t, Options{Pattern: "Hola"})
	if !ci.Re.MatchString("un HOLA") {
		t.Error("sin distinguir mayúsculas debe coincidir")
	}
	cs := mustCompile(t, Options{Pattern: "Hola", CaseSensitive: true})
	if cs.Re.MatchString("un HOLA") || !cs.Re.MatchString("un Hola") {
		t.Error("distinguiendo mayúsculas solo coincide la misma forma")
	}
	w := mustCompile(t, Options{Pattern: "id", CaseSensitive: true, Word: true})
	if !w.Re.MatchString("el id es") || w.Re.MatchString("valid") || w.Re.MatchString("idx") {
		t.Error("palabra completa no debe coincidir dentro de otra palabra")
	}
	// la palabra completa con una alternancia envuelve a toda la alternancia
	alt := mustCompile(t, Options{Pattern: "foo|bar", Regex: true, CaseSensitive: true, Word: true})
	if alt.Re.MatchString("foobar") || !alt.Re.MatchString("un bar.") {
		t.Error("\\b(?:foo|bar)\\b")
	}
}

func TestCompileErrorsAreExplained(t *testing.T) {
	cases := []struct{ pat, want string }{
		{"(abc", "paréntesis"},
		{"abc)", "paréntesis"},
		{"[a-", "corchete"},
		{"*x", "repetir"},
		{`(?=x)`, "RE2"},
		{`(a)\1`, "referencias hacia atrás"},
		{`abc\`, "barra invertida"},
		{"[z-a]", "Rango"},
	}
	for _, c := range cases {
		_, err := Compile(Options{Pattern: c.pat, Regex: true})
		var se *SyntaxError
		if !errors.As(err, &se) {
			t.Errorf("%q: se esperaba *SyntaxError, salió %v", c.pat, err)
			continue
		}
		if !strings.Contains(se.Reason+" "+se.Hint, c.want) {
			t.Errorf("%q: la explicación %q / %q no menciona %q", c.pat, se.Reason, se.Hint, c.want)
		}
	}
	if _, err := Compile(Options{Pattern: "  "}); !errors.Is(err, ErrEmpty) {
		t.Errorf("un patrón vacío debe dar ErrEmpty, dio %v", err)
	}
	if _, err := Compile(Options{Pattern: strings.Repeat("a", MaxPattern+1)}); err == nil {
		t.Error("un patrón larguísimo debe rechazarse")
	}
	// como literal, los mismos caracteres no son un error
	if _, err := Compile(Options{Pattern: "(abc"}); err != nil {
		t.Errorf("literal «(abc»: %v", err)
	}
}

func TestNeedExtraction(t *testing.T) {
	cases := []struct {
		o    Options
		want []string
		kind byte // 0 sin condición
	}{
		{Options{Pattern: "ServidorHTTP", CaseSensitive: true}, []string{"ServidorHTTP"}, 'l'},
		{Options{Pattern: `func\s+(\w+)Handler`, Regex: true, CaseSensitive: true}, []string{"Handler", "func"}, '&'},
		{Options{Pattern: `foo|barbaz`, Regex: true, CaseSensitive: true}, []string{"foo", "barbaz"}, '|'},
		{Options{Pattern: `a.c`, Regex: true, CaseSensitive: true}, nil, 0},
		{Options{Pattern: `fo|barbaz`, Regex: true, CaseSensitive: true}, nil, 0}, // una alternativa sin literal útil: no se preselecciona
		{Options{Pattern: `(?:abc)*def`, Regex: true, CaseSensitive: true}, []string{"def"}, 'l'},
		{Options{Pattern: `\bTODO\b`, Regex: true, CaseSensitive: true}, []string{"TODO"}, 'l'},
		{Options{Pattern: `colou?r`, Regex: true, CaseSensitive: true}, []string{"colo"}, 'l'},
	}
	for _, c := range cases {
		m := mustCompile(t, c.o)
		if c.kind == 0 {
			if m.Need != nil {
				t.Errorf("%q: no debería haber condición, hay %v", c.o.Pattern, m.Need.Literals())
			}
			continue
		}
		if m.Need == nil || m.Need.Op != c.kind {
			t.Errorf("%q: condición %+v, se esperaba tipo %q", c.o.Pattern, m.Need, c.kind)
			continue
		}
		got := m.Need.Literals()
		if !sameSet(got, c.want) {
			t.Errorf("%q: literales %v, se esperaban %v", c.o.Pattern, got, c.want)
		}
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, v := range m {
		if v != 0 {
			return false
		}
	}
	return true
}

func TestNeedFoldAndSQL(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "100%_listo"})
	if m.Need == nil || m.Need.Op != 'l' || !m.Need.Fold {
		t.Fatalf("sin distinguir mayúsculas se preselecciona con ILIKE: %+v", m.Need)
	}
	cond, args := m.Need.SQL(3)
	if cond != "content ILIKE $3" || len(args) != 1 || args[0] != `%100\%\_listo%` {
		t.Errorf("SQL = %q %v: los comodines de LIKE deben ir escapados", cond, args)
	}
	cs := mustCompile(t, Options{Pattern: "ab|cde|fghi", Regex: true, CaseSensitive: true})
	if cs.Need != nil {
		t.Errorf("«ab» es demasiado corto: no se preselecciona (%v)", cs.Need.Literals())
	}
	and := mustCompile(t, Options{Pattern: `abc.*def`, Regex: true, CaseSensitive: true})
	cond, args = and.Need.SQL(2)
	if cond != "(content LIKE $2 AND content LIKE $3)" || len(args) != 2 {
		t.Errorf("SQL = %q %v", cond, args)
	}
	// con letras no ASCII sin distinguir mayúsculas PostgreSQL y Go pueden discrepar: no se preselecciona
	if u := mustCompile(t, Options{Pattern: "ñandú"}); u.Need != nil {
		t.Errorf("no ASCII e insensible: sin condición, hay %v", u.Need.Literals())
	}
	if u := mustCompile(t, Options{Pattern: "ñandú", CaseSensitive: true}); u.Need == nil {
		t.Error("no ASCII pero distinguiendo mayúsculas sí es seguro preseleccionar")
	}
}

const sample = "uno\ndos foo\ntres\ncuatro\ncinco\nseis foo foo\nsiete\nocho\nnueve\ndiez\nonce\ndoce foo\n"

func TestFindContextBlocksAndSpans(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "foo", CaseSensitive: true})
	f := Find(m, sample, 2)
	if f == nil || f.Matches != 3 || f.Total != 4 {
		t.Fatalf("Matches/Total = %+v", f)
	}
	// 2 líneas de contexto: @2 cubre 1..4, @6 cubre 4..8 → se funden en un bloque 1..8; @12 cubre 10..12 → segundo bloque
	if len(f.Blocks) != 2 {
		t.Fatalf("bloques = %d, se esperaban 2", len(f.Blocks))
	}
	var nums [][]int
	for _, b := range f.Blocks {
		var ns []int
		for _, l := range b {
			ns = append(ns, l.N)
		}
		nums = append(nums, ns)
	}
	want := [][]int{{1, 2, 3, 4, 5, 6, 7, 8}, {10, 11, 12}}
	if !reflect.DeepEqual(nums, want) {
		t.Fatalf("líneas por bloque = %v, se esperaba %v", nums, want)
	}
	six := f.Blocks[0][5]
	if !six.Hit || len(six.Spans) != 2 || six.Spans[0] != [2]int{5, 8} || six.Spans[1] != [2]int{9, 12} {
		t.Errorf("línea 6: %+v", six)
	}
	segs := six.Segments()
	if len(segs) != 4 || !segs[1].Hit || segs[0].Text != "seis " || segs[2].Text != " " {
		t.Errorf("segmentos de la línea 6: %+v", segs)
	}
	if f.Blocks[0][2].Hit {
		t.Error("la línea 3 es contexto, no coincidencia")
	}
}

func TestFindContextDoesNotSwallowNextHit(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "x", CaseSensitive: true})
	f := Find(m, "x\nx\nx\n", 2)
	if f == nil || len(f.Blocks) != 1 || len(f.Blocks[0]) != 3 {
		t.Fatalf("%+v", f)
	}
	for _, l := range f.Blocks[0] {
		if !l.Hit {
			t.Errorf("la línea %d debe marcarse como coincidencia", l.N)
		}
	}
}

func TestFindNumberingMatchesFileView(t *testing.T) {
	// la vista de archivo cuenta CRLF como un salto y no cuenta el último salto
	m := mustCompile(t, Options{Pattern: "dos", CaseSensitive: true})
	f := Find(m, "uno\r\ndos\r\ntres\r\n", 0)
	if f == nil || f.Blocks[0][0].N != 2 {
		t.Fatalf("%+v", f)
	}
}

func TestFindNoMatchAndEmptyMatches(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "zzz"})
	if Find(m, sample, 2) != nil {
		t.Error("sin coincidencias debe dar nil")
	}
	e := mustCompile(t, Options{Pattern: "x*", Regex: true})
	if Find(e, "abc\n", 2) != nil {
		t.Error("una expresión que solo coincide vacía no debe marcar nada")
	}
}

func TestFindUnicodeAndLongLines(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "ñandú", CaseSensitive: true})
	f := Find(m, "el ñandú corre\n", 0)
	if f == nil || f.Blocks[0][0].Spans[0] != [2]int{3, 10} {
		t.Fatalf("%+v", f)
	}
	long := strings.Repeat("é", 600) + "NEEDLE" + strings.Repeat("ü", 600)
	m2 := mustCompile(t, Options{Pattern: "NEEDLE", CaseSensitive: true})
	g := Find(m2, long+"\n", 0)
	if g == nil {
		t.Fatal("no encontró en una línea larga")
	}
	ln := g.Blocks[0][0]
	if !ln.Cut || !ln.CutL || !ln.CutR || len(ln.Text) > 2*maxLineBytes {
		t.Errorf("la línea larga debe recortarse: %d bytes", len(ln.Text))
	}
	segs := ln.Segments()
	hits := 0
	for _, s := range segs {
		if s.Hit {
			hits++
			if s.Text != "NEEDLE" {
				t.Errorf("tramo marcado %q", s.Text)
			}
		}
	}
	if hits != 1 {
		t.Errorf("marcas = %d", hits)
	}
	for _, s := range segs {
		for _, r := range s.Text {
			if r == '\uFFFD' {
				t.Fatal("el recorte partió un carácter UTF-8")
			}
		}
	}
}

func TestFindCapsMatchesPerFile(t *testing.T) {
	m := mustCompile(t, Options{Pattern: "a", CaseSensitive: true})
	f := Find(m, strings.Repeat("a\n", MaxLinesPerFile+50), 0)
	if f == nil || !f.Capped || f.Matches != MaxLinesPerFile+50 {
		t.Fatalf("Matches=%d Capped=%v", f.Matches, f.Capped)
	}
	n := 0
	for _, b := range f.Blocks {
		n += len(b)
	}
	if n != MaxLinesPerFile {
		t.Errorf("se guardan %d líneas, se esperaban %d", n, MaxLinesPerFile)
	}
}

func TestParseQueryFilters(t *testing.T) {
	pat, f := ParseQuery(`func  main ruta:src/** -ruta:vendor lenguaje:go agente:ana`)
	if pat != "func  main" {
		t.Errorf("patrón %q: debe conservar los espacios", pat)
	}
	if !reflect.DeepEqual(f.Paths, []string{"src/**"}) || !reflect.DeepEqual(f.NotPaths, []string{"vendor"}) || !reflect.DeepEqual(f.Langs, []string{"go"}) || f.Agent != "ana" {
		t.Errorf("filtros %+v", f)
	}
	pat, f = ParseQuery(`ruta:"mi carpeta/x" hola ruta:a.go mundo`)
	if pat != "hola mundo" || !reflect.DeepEqual(f.Paths, []string{"mi carpeta/x", "a.go"}) {
		t.Errorf("%q %+v", pat, f)
	}
	_, f = ParseQuery(`x archivo:a.go -archivo:*_test.go -lenguaje:markdown -agente:robot -agent:Robot`)
	if !reflect.DeepEqual(f.Names, []string{"a.go"}) || !reflect.DeepEqual(f.NotNames, []string{"*_test.go"}) ||
		!reflect.DeepEqual(f.NotLangs, []string{"markdown"}) || !reflect.DeepEqual(f.NotAgents, []string{"robot"}) {
		t.Errorf("filtros nuevos %+v", f)
	}
	if f.AuthorOK("ROBOT") || !f.AuthorOK("ana") {
		t.Error("-agente:")
	}
	pass := f.PathFilter()
	for p, want := range map[string]bool{"a.go": true, "cmd/a.go": true, "cmd/aa.go": false, "cmd/a.gob": false, "a_test.go": false} {
		if pass(p) != want {
			t.Errorf("archivo: %s", p)
		}
	}
	// un «ruta:» sin valor, o con otra clave, es texto buscado
	pat, f = ParseQuery(`http://x.com ruta: clave:valor`)
	if pat != "http://x.com ruta: clave:valor" || f.Any() {
		t.Errorf("%q %+v", pat, f)
	}
	if Unquote(`"func main"`) != "func main" || Unquote(`""x""`) != `"x"` || Unquote(`"`) != `"` {
		t.Error("Unquote")
	}
}

func TestPathFilters(t *testing.T) {
	cases := []struct {
		f    Filters
		path string
		want bool
	}{
		{Filters{Paths: []string{"src/web"}}, "internal/SRC/web/a.go", true},
		{Filters{Paths: []string{"*.go"}}, "a/b/c.go", true},
		{Filters{Paths: []string{"*.go"}}, "a/b/c.gox", false},
		{Filters{Paths: []string{"src/*.go"}}, "src/a.go", true},
		{Filters{Paths: []string{"src/*.go"}}, "src/x/a.go", false},
		{Filters{Paths: []string{"src/**/*.go"}}, "src/x/y/a.go", true},
		{Filters{Paths: []string{"src/**/*.go"}}, "src/a.go", true},
		{Filters{NotPaths: []string{"vendor"}}, "vendor/x.go", false},
		{Filters{NotPaths: []string{"vendor"}}, "internal/x.go", true},
		{Filters{Paths: []string{"internal"}, NotPaths: []string{"_test"}}, "internal/a_test.go", false},
		{Filters{Langs: []string{"go"}}, "x/main.go", true},
		{Filters{Langs: []string{"go"}}, "x/main.rs", false},
		{Filters{Langs: []string{"rust"}}, "x/main.rs", true},
		{Filters{Langs: []string{"js"}}, "web/app.js", true},
		{Filters{Langs: []string{"typescript"}}, "web/app.tsx", true},
	}
	for _, c := range cases {
		if got := c.f.PathFilter()(c.path); got != c.want {
			t.Errorf("%+v sobre %q = %v, se esperaba %v", c.f, c.path, got, c.want)
		}
	}
	var unk *UnknownLangError
	if _, _, err := Select(context.Background(), Filters{Langs: []string{"klingon"}}, nil); !errors.As(err, &unk) || len(unk.Langs) != 1 {
		t.Errorf("lenguaje desconocido no detectado: %v", err)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"texto", []byte("package a\n"), ""},
		{"vacío", nil, ""},
		{"NUL", []byte("ab\x00cd"), SkipBinary},
		{"no UTF-8", []byte{0xff, 0xfe, 'a'}, SkipBinary},
		{"minificado", []byte(strings.Repeat("a;", 15000)), SkipMinified},
		{"líneas largas pero normales", []byte(strings.Repeat(strings.Repeat("a", 500)+"\n", 100)), ""},
	}
	for _, c := range cases {
		if got := Classify(c.data); got != c.want {
			t.Errorf("%s: %q, se esperaba %q", c.name, got, c.want)
		}
	}
}

func TestLooksLikeRegex(t *testing.T) {
	for _, s := range []string{`foo.*bar`, `\bid\b`, `^func`, `a|b`, `[a-z]+`} {
		if !LooksLikeRegex(s) {
			t.Errorf("%q parece una expresión regular", s)
		}
	}
	for _, s := range []string{`func main`, `x := 1`, `http://a.b`} {
		if LooksLikeRegex(s) {
			t.Errorf("%q no parece una expresión regular", s)
		}
	}
}

// Sin `ruta:`, lo generado y las dependencias quedan fuera, estén en la raíz del proyecto o dentro de otra carpeta.
func TestIsNoiseDependencies(t *testing.T) {
	for p, want := range map[string]bool{
		"vendor/x/x.go": true, "a/vendor/x.go": true, "node_modules/x/i.js": true, "web/node_modules/i.js": true,
		"dist/app.js": true, "web/Vendor/x.js": true,
		"src/vendor.go": false, "src/myvendor/x.go": false, "distancia/a.go": false,
	} {
		if got := IsNoise(p); got != want {
			t.Errorf("IsNoise(%q) = %v, se esperaba %v", p, got, want)
		}
	}
}
