package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElRepartoDeUnEquipoPorLaAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	mine := f.token(t, f.ana, f.ana, authz.OrgTeams, authz.OrgRead)
	if code, o, _ := f.send("POST", "/api/v1/orgs/acme/teams", mine, `{"slug":"revisores"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	const team = "/api/v1/orgs/acme/teams/revisores"
	rule := func() map[string]any {
		code, o, _ := f.send("GET", team, mine, "")
		if code != 200 {
			t.Fatalf("leer: %d %v", code, o)
		}
		r, _ := o["review_assignment"].(map[string]any)
		return r
	}
	if got := rule(); got["method"] != "off" {
		t.Errorf("de fábrica: %v", got)
	}
	if code, o, _ := f.send("PATCH", team, mine, `{"review_assignment":{"method":"carga","count":2}}`); code != 204 {
		t.Fatalf("encender: %d %v", code, o)
	}
	if got := rule(); got["method"] != "carga" || got["count"] != float64(2) {
		t.Errorf("guardado: %v", got)
	}
	if code, o, _ := f.send("PATCH", team, mine, `{"review_assignment":{"count":2}}`); code != 400 {
		t.Errorf("sin método: %d %v", code, o)
	}
}
