package terminal

import (
	"strings"
	"testing"
)

// «jh abrir» dice la dirección de la web de lo que se nombra, sin pedir nada al servidor.
func TestAbrirDiceLaDireccion(t *testing.T) {
	const s = "https://hub.example.com"
	dir := conSesion(t, s)
	code, out, errs := correr(dir, "abrir", "o/p", "src/a.go:3-9", "--cambio", "@7")
	if code != salidaBien || strings.TrimSpace(out) != s+"/o/p/archivo/@7/src/a.go#L3-L9" {
		t.Errorf("%d %q %q", code, out, errs)
	}
	code, out, errs = correr(dir, "abrir", "o/p", "issue", "7", "--json")
	if code != salidaBien || !strings.Contains(out, s+"/o/p/issues/7") {
		t.Errorf("json: %d %q %q", code, out, errs)
	}
	for _, args := range [][]string{{"o/p", "issue", "x"}, {"o/p", "a/../b"}, {"nada"}} {
		if code, out, _ := correr(dir, append([]string{"abrir"}, args...)...); code != salidaUso {
			t.Errorf("%q: %d %q", args, code, out)
		}
	}
}
