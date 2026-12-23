package comprobar

import (
	"strings"
	"testing"
)

func TestJigDesdeFueraDiceComoAbrirlo(t *testing.T) {
	cerrado := JigDesdeFuera("")
	if cerrado.Estado != Aviso || !strings.Contains(cerrado.Remedio, "JIGHUB_JIGD_PUBLIC_URL") {
		t.Errorf("cerrado: %+v", cerrado)
	}
	if abierto := JigDesdeFuera("https://jig.example.com"); abierto.Estado != Bien || abierto.Remedio != "" {
		t.Errorf("abierto: %+v", abierto)
	}
}
