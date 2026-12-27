package fuentes

import (
	"errors"
	"slices"
	"testing"

	"jighub/internal/symbols"
)

func TestTramoDeLineas(t *testing.T) {
	for _, c := range []struct{ from, to, wantFrom, wantTo int }{{3, 0, 3, 3}, {2, 5, 2, 5}, {8, 40, 8, 10}} {
		from, to, err := lineRange(c.from, c.to, 10)
		if err != nil || from != c.wantFrom || to != c.wantTo {
			t.Errorf("%+v: %d-%d %v", c, from, to, err)
		}
	}
	for _, c := range [][2]int{{0, 4}, {5, 2}, {11, 12}, {-1, 1}} {
		if _, _, err := lineRange(c[0], c[1], 10); !errors.Is(err, ErrLineas) {
			t.Errorf("%v debería fallar: %v", c, err)
		}
	}
}

func TestLineasDeUnSimbolo(t *testing.T) {
	src := []byte("package a\n\ntype T struct{}\n\nfunc (t T) Suma() int {\n\treturn 1\n}\n\nfunc otra() {}\n")
	syms := symbols.Extract(symbols.LangOf("a.go"), src)
	for _, name := range []string{"Suma", "T.Suma"} {
		from, to, err := symbolLines(symbols.LangOf("a.go"), src, syms, name)
		if err != nil || from != 5 || to != 7 {
			t.Errorf("%s: %d-%d %v", name, from, to, err)
		}
	}
	if _, _, err := symbolLines(symbols.LangOf("a.go"), src, syms, "Resta"); !errors.Is(err, ErrSimbolo) {
		t.Errorf("un símbolo que no está: %v", err)
	}
}

func TestEnQueFuncionCaenUnasLineas(t *testing.T) {
	src := []byte("package a\n\ntype T struct{}\n\nfunc (t T) Suma() int {\n\treturn 1\n}\n\nfunc otra() {}\n")
	lang := symbols.LangOf("a.go")
	syms := symbols.Extract(lang, src)
	for _, c := range []struct {
		from, to int
		want     []string
	}{{6, 6, []string{"Suma"}}, {8, 8, nil}, {6, 9, []string{"otra", "Suma"}}} {
		if got := enclosing(lang, src, syms, c.from, c.to); !slices.Equal(got, c.want) {
			t.Errorf("%d-%d: %v, se esperaba %v", c.from, c.to, got, c.want)
		}
	}
}
