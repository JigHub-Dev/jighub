package web_test

import (
	"net/url"
	"testing"
)

// path sin line comenta el archivo entero, también uno binario; tiene que ser uno de los que cambian.
func TestComentarUnArchivoEnteroDeUnCambio(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"a.go":     []byte("package a\n"),
		"logo.bin": {0, 1, 2, 3},
	})
	const post = "/equipo/jig/cambio/1/comentarios"
	const lista = "/equipo/jig/cambio/1/comentarios.json"

	expect(t, e.comentaJSON(t, post, `{"body":"sobra este binario","path":"logo.bin"}`), 201, `"path":"logo.bin"`, `"line":0`)
	expect(t, e.get(t, lista), 200, "sobra este binario", `"side":"new"`)
	expect(t, e.get(t, "/equipo/jig/cambio/1"), 200, "sobra este binario", "archivo entero")
	for _, body := range []string{
		`{"body":"x","path":"no-esta.go"}`,
		`{"body":"x","path":"a.go","start":1}`,
	} {
		expect(t, e.comentaJSON(t, post, body), 422)
	}

	e.cookie = nil
	if w := e.comentaJSON(t, post, `{"body":"colado","path":"a.go"}`); w.Code == 201 {
		t.Fatalf("sin sesión se comentó: %s", w.Body)
	}
	mustNotContain(t, "los hilos", e.get(t, lista).Body.String(), "colado")
}

// En una propuesta, igual, y el hilo no queda como de una versión anterior.
func TestComentarUnArchivoEnteroDeUnaPropuestaEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"# Guía\n", "", ""}})
	const post = "/equipo/jig/propuestas/1/cambio/1/comentarios"
	expect(t, e.comentaJSON(t, post, `{"body":"va en otra carpeta","path":"docs/guia.md"}`), 201, `"line":0`)
	expect(t, e.comentaJSON(t, post, `{"body":"x","path":"docs/otra.md"}`), 422)
	w := e.get(t, "/equipo/jig/propuestas/1/cambio/1/comentarios.json")
	expect(t, w, 200, "va en otra carpeta")
	mustNotContain(t, "los hilos", w.Body.String(), `"outdated":true`)
}
