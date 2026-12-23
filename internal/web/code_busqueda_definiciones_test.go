package web_test

import "testing"

// Al buscar un identificador ya indexado, la búsqueda dice dónde se define.
func TestBusquedaDiceDondeSeDefine(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	e.get(t, "/equipo/jig/simbolos?q=ServidorHTTP") // indexa los símbolos del @2
	b := body(e.get(t, B+"&q=ServidorHTTP"))
	mustContain(t, "definición", b, "Se define en", "main.go:11", `href="/equipo/jig/archivo/@2/main.go#L11"`)
	notContain(t, "dos palabras", body(e.get(t, B+"&q=func+main")), "Se define en")
}

// «símbolo:Nombre» no es texto que buscar: lleva a la página de símbolos.
func TestBuscarSimboloVaASimbolos(t *testing.T) {
	e := newBusqEnv(t, busqRepo(0))
	for path, want := range map[string]string{
		"/equipo/jig/buscar?q=s%C3%ADmbolo%3AhandleB":            "/equipo/jig/simbolos?q=handleB",
		"/equipo/jig/buscar?modo=texto&q=simbolo%3AhandleB&en=1": "/equipo/jig/simbolos?en=1&q=handleB",
	} {
		if w := e.get(t, path); w.Code != 303 || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %q, quería %q", path, w.Code, w.Header().Get("Location"), want)
		}
	}
	expect(t, e.get(t, B+"&q=symbol%3Ax+y"), 200)
}
