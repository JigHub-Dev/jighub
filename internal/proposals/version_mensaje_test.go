package proposals

import (
	"strings"
	"testing"
)

// El mismo texto sale en la web, la API, jh y MCP: no puede mandar solo a pulsar.
func TestVersionChangedSirveFueraDeLaWeb(t *testing.T) {
	msg := (&ErrVersionChanged{Number: 1, Seen: 1, Current: 2}).Error()
	if !strings.Contains(msg, "repite con ella") || strings.Contains(msg, "vuelve a pulsar") {
		t.Fatalf("mensaje: %s", msg)
	}
}
