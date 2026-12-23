package codesearch_test

import (
	"strings"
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

func TestTrunkRef(t *testing.T) {
	for _, c := range []struct{ raw, ref, q, want string }{
		{"proyecto:a/b tronco:v1 hola", "", "proyecto:a/b hola", "v1@tip"},
		{"proyecto:a/b tronco:v1 hola", "@35", "proyecto:a/b hola", "v1@35"},
		{"proyecto:a/b tronco:v1 hola", "v1@3", "proyecto:a/b hola", "v1@3"},
		{"tronco:principal hola", "", "hola", ""},
		{"hola", "verde", "hola", "verde"},
	} {
		q, ref, err := codesearch.TrunkRef(c.raw, c.ref)
		if err != nil || strings.TrimSpace(q) != c.q || ref != c.want {
			t.Errorf("%q %q: %q %q %v", c.raw, c.ref, q, ref, err)
		}
	}
	for _, c := range [][2]string{{"tronco:v1 hola", ""}, {"proyecto:a/b tronco:v1 hola", "v2@3"}} {
		if _, _, err := codesearch.TrunkRef(c[0], c[1]); err == nil {
			t.Errorf("%q %q debía fallar", c[0], c[1])
		}
	}
}
