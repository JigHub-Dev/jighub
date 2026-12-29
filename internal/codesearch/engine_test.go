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
