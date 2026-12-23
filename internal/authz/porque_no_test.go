package authz_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Un «no» dice qué permiso falta y quién lo da; y solo los frenos se cuentan como frenos.
func TestElNoDiceQueFaltaYQuien(t *testing.T) {
	if got := authz.DeniedText(authz.OrgSettings, false); !strings.Contains(got, "org.settings") || !strings.Contains(got, "dueño de la organización") {
		t.Errorf("persona: %s", got)
	}
	if got := authz.DeniedText(authz.OrgSettings, true); !strings.Contains(got, "Lo decide una persona") {
		t.Errorf("agente: %s", got)
	}
	for _, reason := range []string{"sin acceso al proyecto", "no eres de la organización", "hace falta el rol owner y el actual es reader", "solo una persona decide esto"} {
		if got := (authz.Decision{Reason: reason}).Brake(); got != "" {
			t.Errorf("%q no es un freno: %q", reason, got)
		}
	}
	paused := authz.Decision{Reason: "el agente está en pausa"}
	if paused.Brake() == "" || authz.WhoLifts(paused.Brake()) == "" {
		t.Error("la pausa es un freno y alguien la quita")
	}
}
