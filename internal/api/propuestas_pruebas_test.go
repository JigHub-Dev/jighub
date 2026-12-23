package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Aprobar las pruebas de una propuesta de fuera por la API: la versión mirada, quien puede unir y siempre una persona.
func TestAPIAprobarPruebas(t *testing.T) {
	a := newAutoAPI(t) // la #1 la propone beto, que no puede entrar cambios
	_, agente := a.agenteDe(t, a.diego, "claude-diego", authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	url := autoBase + "/1/approve-run"
	fuera, err := a.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	for who, tok := range map[string]string{
		"sin project.land": a.token(t, a.beto, a.beto, authz.ProjectRead, authz.ProjectPropose),
		"de fuera":         a.token(t, fuera, fuera, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand),
		"un agente":        agente,
	} {
		if code, o, _ := a.send("POST", url, tok, `{"version":1}`); code != 403 {
			t.Fatalf("%s: %d %v", who, code, o)
		}
	}
	if code, o, _ := a.send("POST", url, a.landTok, `{}`); code != 422 {
		t.Fatalf("sin versión: %d %v", code, o)
	}
	if code, o, _ := a.send("POST", url, a.landTok, `{"version":7}`); code != 409 {
		t.Fatalf("otra versión: %d %v", code, o)
	}
	if got := a.pr(a.pub).ChecksOK; got != "" {
		t.Fatalf("nada de lo rechazado aprueba: %q", got)
	}
	if code, o, _ := a.send("POST", url, a.landTok, `{"version":1}`); code != 200 {
		t.Fatalf("quien mantiene: %d %v", code, o)
	}
	if got := a.pr(a.pub).ChecksOK; got != "diego" {
		t.Fatalf("aprobadas por: %q", got)
	}
}
