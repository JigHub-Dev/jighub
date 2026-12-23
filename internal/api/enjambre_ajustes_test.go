package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los ajustes del enjambre de una vez: los leen los miembros (también un agente, y con jh) y por la API no se copian.
func TestAjustesDelEnjambreDeUnaVez(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead) // jh pide user.read para entrar
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"

	code, obj, _ := f.send("GET", priv+"/swarm/settings", bot, "")
	if code != 200 {
		t.Fatalf("agente miembro: %d %v", code, obj)
	}
	queue, questions, alerts := obj["queue"].(map[string]any), obj["questions"].(map[string]any), obj["alerts"].(map[string]any)
	if queue["lease_hours"] != float64(2) || queue["on_clash"] != "avisar" || questions["ttl_hours"] != float64(72) ||
		alerts["no_land_minutes"] != float64(120) || alerts["defaults"] != true {
		t.Errorf("ajustes de fábrica: %v", obj)
	}

	nora, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	fuera := f.token(t, nora, nora, authz.ProjectRead)
	if code, _, _ := f.send("GET", priv+"/swarm/settings", fuera, ""); code != 404 {
		t.Errorf("privado sin acceso: %d", code)
	}
	if code, _, _ := f.send("GET", pub+"/swarm/settings", fuera, ""); code != 403 {
		t.Errorf("público sin ser miembro: %d", code)
	}

	codigo, out := jhDe(t, f.servidor(t), ana)("enjambre", "ajustes", "acme/cerrado")
	if codigo != 0 || !strings.Contains(out, "Cola: plazo 2 h") || !strings.Contains(out, "/acme/cerrado/ajustes/copiar-enjambre") {
		t.Errorf("jh enjambre ajustes: %d %s", codigo, out)
	}

	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _ = f.send("POST", "/api/v1/orgs/acme/settings-copy", admin, `{"source":"cerrado","projects":["abierto"],"settings":["queue_limits"]}`)
	if code != 400 {
		t.Errorf("copiar el enjambre por la API: %d %v", code, obj)
	}
}
