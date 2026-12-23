package wiki

import (
	"slices"
	"testing"
)

func TestTerminosDeBusqueda(t *testing.T) {
	for query, want := range map[string]struct {
		patterns []string
		first    string
	}{
		"Autenticación  con Ñandú": {[]string{"%autenticacion%", "%con%", "%nandu%"}, "autenticacion"},
		`"sin  Tildes" 50%_`:       {[]string{"%sin tildes%", `%50\%\_%`}, "sin tildes"},
		`""   `:                    {nil, ""},
		"a b c d e f g h i j":      {[]string{"%a%", "%b%", "%c%", "%d%", "%e%", "%f%", "%g%", "%h%"}, "a"},
	} {
		patterns, first := Terms(query)
		if !slices.Equal(patterns, want.patterns) || first != want.first {
			t.Errorf("%q: %q %q", query, patterns, first)
		}
	}
}
