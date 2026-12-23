package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los topes de la organización vienen apagados y los pone una persona que la dirige, con org.defaults marcado; un agente no,
// aunque su token lo lleve.
func TestTopesDeLaOrganizacionPorLaAPISonDePersonas(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withCommunity()
	ctx := context.Background()
	for _, m := range []store.UpsertOrgMemberParams{{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}, {OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}} {
		if err := f.q.UpsertOrgMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/orgs/acme/moderation/open-caps"
	owner := f.token(t, f.ana, f.ana, authz.OrgDefaults, authz.OrgRead, authz.ProjectRead)
	code, obj, _ := f.send("GET", path, owner, "")
	if code != 200 || obj["issues"] != float64(0) || obj["proposals"] != float64(0) || obj["discussions"] != float64(0) {
		t.Fatalf("por omisión: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", path, f.token(t, f.ana, f.ana, authz.OrgRead), `{"issues":1}`); code != 403 {
		t.Fatalf("sin org.defaults: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", path, f.token(t, f.bot, f.ana, authz.OrgDefaults), `{"issues":1}`); code != 403 || errCode(obj) != "people_only" {
		t.Fatalf("un agente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", path, owner, `{"issues":-1}`); code != 422 {
		t.Fatalf("fuera de rango: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", path, owner, `{"issues":10,"proposals":5}`); code != 200 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", path, owner, `{"discussions":2}`); code != 200 || obj["issues"] != float64(10) || obj["discussions"] != float64(2) {
		t.Fatalf("cambia solo lo dado: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'moderation.org.open_caps.set'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditoría: %d %v", n, err)
	}
}
