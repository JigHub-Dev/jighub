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
}
