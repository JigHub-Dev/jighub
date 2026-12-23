package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// La opción de la organización está apagada por omisión, la cambia una persona dueña con org.defaults y vale para todos sus
// proyectos: el proyecto la hereda y no la puede quitar.
func TestOrgFirstContributions(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withHeld(t) // ana queda de dueña
	const orgPath, held = "/api/v1/orgs/acme/first-contributions", "/api/v1/projects/acme/abierto/held"
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	owner := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgDefaults, authz.ProjectRead, authz.ProjectSettings)
	code, obj, _ := f.send("GET", orgPath, owner, "")
	if code != 200 || obj["enabled"] != false {
		t.Fatalf("por omisión: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", orgPath, f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectSettings), `{"enabled":true}`); code != 403 {
		t.Fatalf("sin org.defaults: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", orgPath, f.token(t, f.bot, f.ana, authz.OrgRead, authz.OrgDefaults), `{"enabled":true}`); code != 403 || errCode(obj) != "person_only" {
		t.Fatalf("un agente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", orgPath, owner, `{}`); code != 400 {
		t.Fatalf("sin enabled: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", orgPath, owner, `{"enabled":true}`); code != 200 || obj["enabled"] != true {
		t.Fatalf("encender: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", held, owner, ""); code != 200 || obj["enabled"] != true || obj["from_org"] != true {
		t.Fatalf("el proyecto la hereda: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", held+"/settings", owner, `{"enabled":false}`); code != 204 {
		t.Fatalf("quitar en el proyecto: %d %v", code, obj)
	}
	if _, obj, _ := f.send("GET", held, owner, ""); obj["enabled"] != true {
		t.Fatalf("el proyecto no la afloja: %v", obj)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'moderation.org.held.setting'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
}
