package web

import (
	"jighub/internal/web/vistas/vcodigo"
	"strings"
	"testing"
)

func TestRegistroNumerado(t *testing.T) {
	out := vcodigo.LogNumbered(vcodigo.LogHTML("uno\n<b>\n"), false)
	for _, want := range []string{`id="R1"><a class="reg-n" href="#R1" data-n="1"`, `</a>uno` + "\n</span>", `id="R2"`, "&lt;b&gt;"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Contains(out, `id="R3"`) {
		t.Error("el salto final no es otra línea")
	}
	if got := vcodigo.LogNumbered("a\nb", true); got != "a\nb" {
		t.Error("recortado no se numera")
	}
}
