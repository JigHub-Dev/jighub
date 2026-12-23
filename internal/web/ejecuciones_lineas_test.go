package web

import (
	"strings"
	"testing"
)

func TestRegistroNumerado(t *testing.T) {
	out := logNumbered(logHTML("uno\n<b>\n"), false)
	for _, want := range []string{`id="R1"><a class="reg-n" href="#R1" data-n="1"`, `</a>uno` + "\n</span>", `id="R2"`, "&lt;b&gt;"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Contains(out, `id="R3"`) {
		t.Error("el salto final no es otra línea")
	}
	if got := logNumbered("a\nb", true); got != "a\nb" {
		t.Error("recortado no se numera")
	}
}
