package incidentes

import (
	"strings"
	"testing"
	"time"
)

func TestCaducadaYTomado(t *testing.T) {
	visto := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	if Caducada(visto, visto.Add(Plazo-time.Second)) || !Caducada(visto, visto.Add(Plazo)) {
		t.Error("la toma caduca justo al cumplir el plazo")
	}
	msg := (&Tomado{Handle: "ana", Agente: "claude-3", Visto: visto}).Error()
	for _, want := range []string{"@ana (agente claude-3)", "03:45 UTC"} {
		if !strings.Contains(msg, want) {
			t.Errorf("falta %q: %s", want, msg)
		}
	}
}
