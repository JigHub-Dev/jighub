package codesearch_test

import (
	"testing"

	"jighub/internal/codesearch"
)

func TestSplitRange(t *testing.T) {
	for _, c := range []struct{ in, rest, org, project string }{
		{"hola", "hola", "", ""},
		{"func  main org:acme", "func  main", "acme", ""},
		{"proyecto:acme/web x ruta:src", "x ruta:src", "", "acme/web"},
		{`repo:"acme/web" x`, "x", "", "acme/web"},
		{`"org:acme" org:`, `"org:acme" org:`, "", ""}, // entre comillas, o sin valor, es texto
	} {
		rest, r := codesearch.SplitRange(c.in)
		if rest != c.rest || r.Org != c.org || r.Project != c.project {
			t.Errorf("%q: %q %+v", c.in, rest, r)
		}
	}
}
