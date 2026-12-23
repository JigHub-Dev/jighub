package web

import (
	"jighub/internal/web/vistas/vcuentas"
	"strings"
	"testing"
)

func TestQRDeDrawsTheFinderPatternInsideTheQuietZone(t *testing.T) {
	q := vcuentas.QrDe("otpauth://totp/jighub:ana?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=jighub")
	// La primera fila empieza con el patrón de posición: 7 módulos oscuros, tras el margen de 4.
	if !strings.HasPrefix(q.Path, "M4 4h7v1h-7z") || !strings.HasPrefix(q.Box, "0 0 ") {
		t.Fatalf("dibujo inesperado: %q %.40q", q.Box, q.Path)
	}
	if empty := vcuentas.QrDe(strings.Repeat("x", 5000)); empty.Path != "" {
		t.Error("un texto que no cabe no dibuja nada")
	}
}
