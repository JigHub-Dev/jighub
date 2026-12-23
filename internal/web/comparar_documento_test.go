package web_test

import "testing"

// Un markdown se ve además por bloques pintados: el mismo diff.json?celdas=1 que un cuaderno.
func TestDocumentoPorBloques(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"docs/guia.md": []byte("# Guía\n\nTexto **nuevo**.\n\n<script>alert(1)</script>\n"),
	})
	body := expect(t, e.get(t, "/equipo/jig/cambio/1/diff.json?celdas=1&archivo=docs/guia.md"), 200,
		`"kind":"documento"`, `"op":"add"`, `\u003cstrong\u003enuevo`)
	mustNotContain(t, "el HTML del archivo no se ejecuta", body, `"md_after":"\u003cscript`)
}
