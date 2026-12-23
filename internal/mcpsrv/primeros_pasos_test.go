package mcpsrv

import (
	"strings"
	"testing"
)

// Quien no ve ningún proyecto sabe qué hacer: un agente, pedir acceso a quien responde por él; una persona, crear uno o entrar en uno.
func TestSinProyectosDiceQueHacer(t *testing.T) {
	if s := noProjects("agent"); !strings.Contains(s, "quien responde por ti") || strings.Contains(s, "create_project") {
		t.Errorf("agente: %s", s)
	}
	if s := noProjects("user"); !strings.Contains(s, "create_project") {
		t.Errorf("persona: %s", s)
	}
}
