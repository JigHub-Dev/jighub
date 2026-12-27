package codesearch

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestExpresionParaElSegundoMotor(t *testing.T) {
	SetSecond("engine")
	t.Cleanup(func() { SetSecond("postgres") })
	lines := []string{"", "foo", "Foo bar_1", "éfooé", "foo\tbar", "ſtraße STRASSE", "\u212a kelvin k", "a&&b [a] aaa a{,3}", "uno.dos(3)", "   ", "ñandú 42", "x\x01y\x7fz"}
	re := func(p string) Options { return Options{Pattern: p, Regex: true, CaseSensitive: true} }
	for _, c := range []struct {
		o    Options
		want string
	}{
		{re(`\w+`), `[\x{30}-\x{39}\x{41}-\x{5A}\x{5F}\x{61}-\x{7A}]+`},
		{re(`\d\s`), `[\x{30}-\x{39}][\x{9}-\x{A}\x{C}-\x{D}\x{20}]`},
		{re(`\W`), `[\x{0}-\x{2F}\x{3A}-\x{40}\x{5B}-\x{5E}\x{60}\x{7B}-\x{10FFFF}]`},
		{re(`\bfoo\B`), `(?-u:\b)foo(?-u:\B)`},
		{re(`[a&&b]`), `[\x{26}\x{61}-\x{62}]`},
		{re(`[a[b]`), `[\x{5B}\x{61}-\x{62}]`},
		{re(`a{,3}`), `a\{,3\}`},
		{re(`\Afoo$|^bar\z`), `(?m:^)foo(?m:$)|(?m:^)bar(?m:$)`},
		{re(`x(a|bc){2,}?y`), `x(?:a|bc){2,}?y`},
		{re(`(ab)*(a*)+c??`), `(?:ab)*(?:a*)+c??`},
		{re(`.(?s:.)`), `.(?s:.)`},
		{re(`x\x01y\x7f`), `x\x{1}y\x{7F}`},
		{re(`a[^\x00-\x{10FFFF}]`), `a[^\x{0}-\x{10FFFF}]`},
		{re(`[^\x{0}-\x{D7FF}]`), `[\x{E000}-\x{10FFFF}]`},
		{Options{Pattern: `k.s`, Regex: true}, `(?i:K).(?i:S)`},
		{Options{Pattern: `[k]`, Regex: true}, `[\x{4B}\x{6B}\x{212A}]`},
		{Options{Pattern: `foo`, Word: true, CaseSensitive: true}, `(?-u:\b)foo(?-u:\b)`},
		{Options{Pattern: `a.b`, Word: true}, `(?-u:\b)(?i:A\.B)(?-u:\b)`},
	} {
		m, err := Compile(c.o)
		if err != nil {
			t.Fatalf("%q: %v", c.o.Pattern, err)
		}
		got := m.engine
		if got.Query != c.want || !got.Regex || !got.Case {
			t.Errorf("%q → %q, se esperaba %q", c.o.Pattern, got.Query, c.want)
			continue
		}
		// Go lee casi toda esa sintaxis: lo traducido tiene que coincidir en lo mismo.
		back, err := regexp.Compile(strings.ReplaceAll(strings.ReplaceAll(got.Query, `(?-u:\b)`, `\b`), `(?-u:\B)`, `\B`))
		if err != nil {
			t.Errorf("%q: %q no compila: %v", c.o.Pattern, got.Query, err)
			continue
		}
		for _, l := range lines {
			if a, b := m.Re.FindAllStringIndex(l, -1), back.FindAllStringIndex(l, -1); !reflect.DeepEqual(a, b) {
				t.Errorf("%q en %q: %v, traducido %v", c.o.Pattern, l, a, b)
			}
		}
	}

	// Un texto literal va tal cual.
	m, err := Compile(Options{Pattern: `a.b(`})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.engine; got.Query != `a.b(` || got.Regex || got.Case {
		t.Errorf("literal: %+v", got)
	}
	// Lo que no cabe en el motor no se pregunta.
	if m, err = Compile(Options{Pattern: strings.Repeat(`\pL`, 8), Regex: true}); err != nil {
		t.Fatal(err)
	} else if m.engine.Query != "" {
		t.Errorf("salió una expresión de %d bytes", len(m.engine.Query))
	}
}
