package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/store"
)

func TestPrimerosPasosDeLaCuenta(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/user/first-steps"
	tok := f.token(t, f.ana, f.ana, "user.read")
	if code, obj, _, _ := f.get(path, tok); code != 503 {
		t.Fatalf("sin conectar: %d %v", code, obj)
	}
	f.a.SetAccountSteps(func(_ context.Context, u store.User) ([]api.AccountStep, error) {
		if u.ID != f.ana.ID {
			t.Errorf("pasos de otra cuenta: %s", u.Handle)
		}
		return []api.AccountStep{{Group: "Tu cuenta", Title: "Registra una passkey", Href: "/ajustes/seguridad", Done: true}, {Title: "Crea un token", Href: "/ajustes/tokens"}}, nil
	})
	code, obj, _, _ := f.get(path, tok)
	if code != 200 || obj["done"] != float64(1) || obj["total"] != float64(2) {
		t.Fatalf("pasos: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(path, f.token(t, f.bot, f.ana, "user.read")); code != 403 {
		t.Errorf("un agente: %d %v", code, obj)
	}
}
