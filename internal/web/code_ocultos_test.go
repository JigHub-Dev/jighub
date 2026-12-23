package web_test

import "testing"

// Lo que no se ve o le da la vuelta al texto se avisa y va marcado con su código, en el código y en el markdown.
func TestCaracteresOcultos(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"a.txt":      []byte("uno\nif x != \"\u202E \u2066\" {\n"),
		"limpio.txt": []byte("año €\n"),
		"nota.md":    []byte("# Nota\n\nignora\u200Btodo\n"),
		"d.json":     []byte("{\"a\": \"x\u200By\"}"),
	})
	b := body(e.get(t, "/equipo/jig/archivo/a.txt"))
	mustContain(t, "código", b, "2 caracteres de este archivo no se ven", `<a href="#L2">2</a>`, `data-u="U+202E"`, `data-u="U+2066"`)
	b = body(e.get(t, "/equipo/jig/archivo/limpio.txt"))
	mustNotContain(t, "limpio", b, "aviso-oculto", "car-oculto")
	b = body(e.get(t, "/equipo/jig/archivo/nota.md"))
	mustContain(t, "markdown", b, "1 carácter de este archivo no se ve", "Abre «Código» para ver dónde.")
	b = body(e.get(t, "/equipo/jig/archivo/d.json"))
	mustContain(t, "json", b, "1 carácter de este archivo", `data-u="U+200B"`)
}
