package api

import (
	"net/http"
	"strings"
	"testing"

	"jighub/internal/parada"
)

// El «no» de un freno le dice a un agente qué hacer ahora; a una persona le llega el motivo sin añadidos.
func TestUnFrenoDiceQueHacerAlAgente(t *testing.T) {
	agente := &bufWriter{h: http.Header{}, agent: true}
	for code, quiere := range map[string][]string{
		parada.Code:        {"No reintentes", "jh cola soltar", "queue_update"},
		"budget_exhausted": {"No reintentes", "jh cola renovar"},
		"outside_hours":    {"jh esperar turno", "for=turn"},
		"cannot_land_now":  {"jh esperar turno", "for=turn"},
	} {
		got := whatNow(agente, code, "Motivo.")
		for _, x := range quiere {
			if !strings.HasPrefix(got, "Motivo. ") || !strings.Contains(got, x) {
				t.Errorf("%s: falta %q en %q", code, x, got)
			}
		}
		if got := whatNow(&bufWriter{h: http.Header{}}, code, "Motivo."); got != "Motivo." {
			t.Errorf("%s a una persona: %q", code, got)
		}
	}
	if got := whatNow(agente, "forbidden", "Motivo."); got != "Motivo." {
		t.Errorf("otro «no»: %q", got)
	}
}
