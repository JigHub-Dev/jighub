package web

import "testing"

// El nombre de un documento en la fila es su primer encabezado, sin formato; lo que parece uno dentro de código no cuenta.
func TestPrimerEncabezado(t *testing.T) {
	for doc, want := range map[string]string{
		"# Guía\n":                                  "Guía",
		"---\nt: 1\n---\n## La *API* `v1` ##\n":     "La API v1",
		"```\n# no\n```\n\n### [Sí](x.md)\n":        "Sí",
		"![logo](a.png)\n\nTítulo\n=====\n":         "Título",
		"<h1 align=\"center\">jig &amp; hub</h1>\n": "jig & hub",
		"#sin-espacio\n\ntexto\n":                   "",
		"# ![solo imagen](a.png)\n## Segundo\n":     "Segundo",
	} {
		if got := firstHeading(doc); got != want {
			t.Errorf("firstHeading(%q) = %q, se esperaba %q", doc, got, want)
		}
	}
}
