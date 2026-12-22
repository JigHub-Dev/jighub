package web

import (
	"regexp"
	"strings"
	"testing"
)

// La base preselecciona con estos patrones: si dejan fuera algo que pathMatch o fuzzyScore aceptan, el archivo no aparece.
func TestFilePreselectionPatterns(t *testing.T) {
	for filter, want := range map[string]string{
		"src/web":      `%src/web%`,
		"A_b%":         `%a\_b\%%`,
		"*.go":         `%%.go%`,
		"a?c[0-9]x":    `%a_c_x%`,
		`a\*b*`:        `%a*b%%`,
		`[\]]_*.templ`: `%_\_%.templ%`,
	} {
		if got := globLike(filter); got != want {
			t.Errorf("globLike(%q) = %q, quería %q", filter, got, want)
		}
	}
	for _, c := range []struct {
		term, path string
		want       bool
	}{
		{"pltgo", "internal/web/paleta.go", true},
		{"pltgo", "paleta/uno.go", false}, // las letras sueltas van en el nombre
		{"a.c", "x/abc", false},           // el punto es un punto
		{"web", "internal/web/x.go", true},
		{"iw", "internal/x.go", false}, // muy corta para letras sueltas
	} {
		if got := regexp.MustCompile(looseRegexp(c.term)).MatchString(c.path); got != c.want {
			t.Errorf("%q en %q: %v", c.term, c.path, got)
		}
	}
}

// Una consulta con decenas de palabras no manda decenas de expresiones regulares contra todo el proyecto.
func TestLooseSearchIsBounded(t *testing.T) {
	for _, c := range []struct {
		terms []string
		want  bool
	}{
		{[]string{"pltgo"}, true},
		{[]string{"ab"}, false},
		{[]string{"aaa", "bbb", "ccc", "ddd", "eee"}, false},
		{[]string{strings.Repeat("a", maxLooseBytes+1)}, false},
	} {
		if got := looseWorth(c.terms); got != c.want {
			t.Errorf("%d palabras: %v", len(c.terms), got)
		}
	}
}
