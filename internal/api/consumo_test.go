package api_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func consumptionOf(t *testing.T, obj map[string]any, key string) map[string]any {
	t.Helper()
	data, _ := obj["data"].([]any)
	for _, v := range data {
		if m := v.(map[string]any); m["key"] == key {
			return m
		}
	}
	return nil
}

func consumptionSetup(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.acc.AgentsPerPerson, f.acc.AgentsPerDay = 10, 10
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x", Accounts: f.acc})
	f.a.SetConsumption(api.ConsumptionTools{Text: &accounts.TextLimit{}})
	f.h = f.a
	return f
}

// Cada cuenta ve lo suyo y solo lo suyo.
func TestElConsumoEsDeQuienPregunta(t *testing.T) {
	f := consumptionSetup(t)
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.UserRead, authz.ProjectRead)

	code, obj, _, _ := f.get("/api/v1/user/consumption", ana)
	if code != 200 || obj["counts_against"] != "you" {
		t.Fatalf("consumo: %d %v", code, obj)
	}
	// setup crea el agente de Ana: cuenta en el suyo y no en el de Beto.
	for key, want := range map[string]float64{"agents_active": 1, "agent_creations": 1} {
		if m := consumptionOf(t, obj, key); m == nil || m["used"] != want || m["limit"] != 10.0 || m["remaining"] != 10-want {
			t.Errorf("%s: %v", key, m)
		}
	}
	if m := consumptionOf(t, obj, "agent_creations"); m["frees_at"] == nil || m["window_seconds"] != 86400.0 {
		t.Errorf("cuándo se libera: %v", m)
	}
	code, obj, _, _ = f.get("/api/v1/user/consumption", beto)
	if code != 200 {
		t.Fatal(code, obj)
	}
	for _, key := range []string{"agents_active", "agent_creations"} {
		if m := consumptionOf(t, obj, key); m == nil || m["used"] != 0.0 {
			t.Errorf("Beto ve lo de Ana en %s: %v", key, m)
		}
	}
	// El agente de Ana gasta de la cuenta de Ana y no ve lo que es solo de ella.
	bot := f.token(t, f.bot, f.ana, authz.UserRead)
	code, obj, _, _ = f.get("/api/v1/user/consumption", bot)
	if code != 200 || obj["counts_against"] != "your_responsible" || consumptionOf(t, obj, "agents_active") != nil || consumptionOf(t, obj, "invitations_sent") != nil {
		t.Fatalf("agente: %d %v", code, obj)
	}
	// Sin user.read salen los de escribir, pero no los de la cuenta.
	code, obj, _, _ = f.get("/api/v1/user/consumption", f.token(t, f.ana, f.ana, authz.ProjectRead))
	if code != 200 || obj["partial"] != true || consumptionOf(t, obj, "agents_active") != nil || consumptionOf(t, obj, "comments_hour") == nil {
		t.Fatalf("sin user.read: %d %v", code, obj)
	}
	if code, _, _, _ := f.get("/api/v1/user/consumption", ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/consumption", beto); code != 404 {
		t.Fatalf("un proyecto que no ve: %d", code)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/abierto/consumption", beto); code != 200 {
		t.Fatalf("proyecto: %d %v", code, obj)
	}
}

// El de una organización, solo para quienes la dirigen.
func TestElConsumoDeUnaOrganizacionEsDeSusDuenas(t *testing.T) {
	f := consumptionSetup(t)
	ctx := context.Background()
	mk := func(h string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	owner, member, outsider := mk("duena"), mk("miembro"), mk("fuera")
	for u, role := range map[*store.User]authz.Role{&owner: authz.RoleOwner, &member: authz.RoleMaintainer} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(u store.User) (int, map[string]any) {
		code, obj, _, _ := f.get("/api/v1/orgs/otra/consumption", f.token(t, u, u, authz.OrgRead))
		return code, obj
	}
	if code, obj := ask(owner); code != 200 || consumptionOf(t, obj, "invitations_pending") == nil {
		t.Fatalf("dueña: %d %v", code, obj)
	}
	if code, obj := ask(member); code != 403 || obj["data"] != nil {
		t.Fatalf("quien no la dirige: %d %v", code, obj)
	}
	for _, u := range []store.User{outsider, f.ana} { // Ana es de acme, no de esta
		if code, obj := ask(u); code != 404 || obj["data"] != nil {
			t.Fatalf("de otra organización (%s): %d %v", u.Handle, code, obj)
		}
	}
}
