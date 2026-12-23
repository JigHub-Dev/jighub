package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func rateWindow(t *testing.T, obj map[string]any, name string) (limit, remaining, used int) {
	t.Helper()
	res, _ := obj["resources"].(map[string]any)
	w, ok := res[name].(map[string]any)
	if !ok {
		t.Fatalf("falta resources.%s: %v", name, obj)
	}
	n := func(k string) int { v, _ := w[k].(float64); return int(v) }
	return n("limit"), n("remaining"), n("used")
}

func TestConsultarElCupoNoGasta(t *testing.T) {
	f := setup(t)
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x", TokenPerMinute: 2, AnonPerMinute: 2})
	reader := f.token(t, f.ana, f.ana, authz.UserRead)
	other := f.token(t, f.beto, f.beto, authz.ProjectRead) // sin user.read también vale
	ask := func(tok, scope string, want int) {
		t.Helper()
		code, obj, _, h := f.get("/api/v1/rate_limit", tok)
		if code != 200 || obj["scope"] != scope {
			t.Fatalf("rate_limit: %d %v", code, obj)
		}
		if limit, rem, used := rateWindow(t, obj, "core"); limit != 2 || rem != want || used != 2-want || h.Get("X-RateLimit-Remaining") == "" {
			t.Fatalf("core: %d %d %d, se esperaban %d", limit, rem, used, want)
		}
	}
	for range 4 {
		ask(reader, "token", 2)
		ask(other, "token", 2)
		ask("", "anonymous", 2)
	}
	for i, want := range []int{200, 200, 429} {
		if code, _, _, _ := f.get("/api/v1/user", reader); code != want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, code, want)
		}
	}
	// Con el cupo gastado se puede seguir preguntando, y el de otro no se ha movido.
	ask(reader, "token", 0)
	ask(other, "token", 2)
	ask("", "anonymous", 2)
	if code, _, _, _ := f.get("/api/v1/rate_limit", "jh_pat_no_existe"); code != 401 {
		t.Fatalf("token malo: %d", code)
	}
}

// Un agente de organización ve su parte y el cupo común.
func TestCupoDeUnAgenteDeOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	org, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "cupos", Name: "Cupos"})
	if err != nil {
		t.Fatal(err)
	}
	member := func(u store.User, role authz.Role) {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
	}
	member(f.ana, authz.RoleOwner)
	agent, err := f.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "cuenta", DisplayName: "cuenta", ResponsibleOrgID: &org.ID, CreatedBy: &f.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	member(agent, authz.RoleContributor)
	tok := f.token(t, agent, f.ana, authz.UserRead)
	lim := api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x"})
	lim.SetOrgAgentsLimit(4)
	f.h = lim
	if code, _, _, _ := f.get("/api/v1/user", tok); code != 200 {
		t.Fatal(code)
	}
	code, obj, _, _ := f.get("/api/v1/rate_limit", tok)
	if code != 200 || obj["scope"] != "organization_agents" {
		t.Fatalf("rate_limit: %d %v", code, obj)
	}
	for name, want := range map[string][2]int{"core": {2, 1}, "agent": {2, 1}, "org_agents": {4, 3}} {
		if limit, rem, _ := rateWindow(t, obj, name); limit != want[0] || rem != want[1] {
			t.Errorf("%s: %d/%d, se esperaba %d/%d", name, rem, limit, want[1], want[0])
		}
	}
}
