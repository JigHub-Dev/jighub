package web_test

import (
	"net/url"
	"testing"
)

// El formulario de propuesta tampoco sube una clave sin confirmarlo.
func TestElFormularioDePropuestaDetieneUnaClave(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	patch := "--- /dev/null\n+++ b/c.go\n@@ -0,0 +1 @@\n+const k = \"" + "AKIA" + "Q7RXM2PL9KD4WZTN" + "\"\n"
	f := url.Values{"titulo": {"una clave"}, "modo": {"parche"}, "parche": {patch}}
	expect(t, e.postForm(t, "/equipo/jig/propuestas", f), 422, "parece que hay claves en c.go", `name="secreto" value="c.go"`)
	// Tampoco como versión nueva de una que ya está abierta.
	limpia := url.Values{"titulo": {"limpia"}, "modo": {"parche"}, "parche": {"--- /dev/null\n+++ b/d.go\n@@ -0,0 +1 @@\n+package d\n"}}
	expect(t, e.postForm(t, "/equipo/jig/propuestas", limpia), 303)
	f.Set("version", "1")
	expect(t, e.postForm(t, "/equipo/jig/propuestas/1/actualizar", f), 422, "parece que hay claves en c.go")
}
