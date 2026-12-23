package terminal

import (
	"bytes"
	"strings"
	"testing"
)

// «ayuda <palabra>» sin una orden con ese nombre enseña las que la mencionan, no la lista entera.
func TestAyudaPorPalabra(t *testing.T) {
	var out bytes.Buffer
	p := &peticion{out: &out}
	p.ayudaGeneral([]string{"ayuda", "verificación"})
	got := out.String()
	if !strings.Contains(got, "Las que la mencionan") || strings.Contains(got, "Si eres un agente") {
		t.Errorf("ayuda por palabra:\n%s", got)
	}
}
