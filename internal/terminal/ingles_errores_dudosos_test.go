package terminal

import (
	"testing"

	"jighub/internal/averia"
)

// Tras un fallo del servidor, jh en inglés decía en español si pudo quedar hecho y si se puede repetir.
func TestLaNotaDeUnFalloDelServidorSaleEnInglés(t *testing.T) {
	for _, safe := range []bool{false, true} {
		nota := averia.Nota("unknown", &averia.Retry{Safe: safe})
		if en := errorEnIngles(nota); en == nota {
			t.Errorf("sin inglés: %q", nota)
		}
	}
}
