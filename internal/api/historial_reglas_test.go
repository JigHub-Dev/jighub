package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
)

func TestHistorialDeLasReglas(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	freeze := congelacion.New(f.pool, authz.New(f.q))
	f.a.SetFreeze(freeze)
	if _, err := freeze.Create(context.Background(), f.caller(f.ana), f.priv,
		congelacion.Input{Ends: time.Now().Add(time.Hour), Reason: "entrega"}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/projects/acme/cerrado/rules/history"
	code, obj, data := f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings), "")
	if code != 200 || len(data) != 1 {
		t.Fatalf("%d %v", code, obj)
	}
	first := data[0].(map[string]any)
	if first["action"] != "project.freeze.created" || first["actor"] != f.ana.Handle || first["detail"].(map[string]any)["motivo"] != "entrega" {
		t.Fatalf("hecho: %v", first)
	}
	// Sin project.settings no se ve.
	if code, obj, _ = f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 403 {
		t.Fatalf("sin ajustes: %d %v", code, obj)
	}
}
