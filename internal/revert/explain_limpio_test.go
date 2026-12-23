package revert_test

import (
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/revert"
)

// Lo que jig dice al negarse llega a la persona sin detalles del servidor.
func TestExplainNoEnsenaRutasDelServidor(t *testing.T) {
	for _, code := range []string{"Forbidden", "InvalidArgument", jigd.CodeOutdated} {
		e := revert.Explain(&jigd.Error{Op: "revert", Code: code, Message: "open /var/lib/jig/proyectos/x/journal: permission denied"})
		if e == nil {
			t.Fatalf("%s: sin explicación", code)
		}
		if strings.Contains(e.Msg, "/var/lib") {
			t.Errorf("%s: enseña la ruta: %q", code, e.Msg)
		}
	}
}
