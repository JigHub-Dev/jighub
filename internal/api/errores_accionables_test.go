package api_test

// Los «no» dicen qué falta y cómo conseguirlo, sin contar nada de lo que hay al otro lado.

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func errDetails(obj map[string]any) (msg string, details map[string]any) {
	e, _ := obj["error"].(map[string]any)
	msg, _ = e["message"].(string)
	details, _ = e["details"].(map[string]any)
	return msg, details
}

func TestElNoPorPermisoDiceCualYComo(t *testing.T) {
	f := setup(t)
	code, obj, _, _ := f.get("/api/v1/user", f.token(t, f.ana, f.ana, authz.ProjectRead))
	msg, d := errDetails(obj)
	if code != 403 || d["permission"] != "user.read" || d["reason"] != "token_permission" {
		t.Fatalf("%d %v", code, obj)
	}
	for _, want := range []string{"(user.read)", "/ajustes/tokens"} {
		if !strings.Contains(msg, want) {
			t.Errorf("falta %q en %q", want, msg)
		}
	}
	// El de un agente manda a quien responde por él.
	_, obj, _, _ = f.get("/api/v1/user", f.token(t, f.bot, f.ana, authz.ProjectRead))
	if msg, _ = errDetails(obj); !strings.Contains(msg, "/ajustes/agentes") {
		t.Errorf("agente: %q", msg)
	}
}

func TestElNoDeUnProyectoEsElMismoExistaONo(t *testing.T) {
	f := setup(t)
	fuera, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"anónimo": "", "externo": f.token(t, fuera, fuera, authz.ProjectRead)} {
		_, hidden, _, _ := f.get("/api/v1/projects/acme/cerrado", token)
		_, none, _, _ := f.get("/api/v1/projects/acme/no-existe", token)
		a, _ := errDetails(hidden)
		b, _ := errDetails(none)
		if a != b || !strings.HasPrefix(a, "No existe ese proyecto o no tienes acceso. ") {
			t.Errorf("%s: %q y %q", name, a, b)
		}
		if strings.Contains(a, "cerrado") || strings.Contains(a, "privado") {
			t.Errorf("%s: revela el proyecto: %q", name, a)
		}
	}
}

func TestElTopeDePeticionesDiceCuantoYCuando(t *testing.T) {
	f := setup(t)
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", AnonPerMinute: 1})
	f.get("/api/v1/projects", "")
	code, obj, _, h := f.get("/api/v1/projects", "")
	msg, d := errDetails(obj)
	if code != 429 || d["limit_per_minute"] != float64(1) || d["remaining"] != float64(0) || d["scope"] != "anonymous" ||
		d["retry_after_seconds"] == nil || h.Get("Retry-After") == "" || !strings.Contains(msg, "Espera") {
		t.Fatalf("%d %v", code, obj)
	}
}
