package tokens_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestAgentLimitedToATrunk(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	x.ex.Troncos = []tokens.ReglaDeTroncos{tokens.ReglaAgente(x.q)}
	understands := true
	x.ex.TrunkScope = func(context.Context) (bool, error) { return understands, nil }
	if err := x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := x.q.AgentTrunksPut(ctx, store.AgentTrunksPutParams{AgentID: x.agent.ID, Trunks: []string{"v1"}}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand}
	raw := x.pat(t, x.agent, x.person, perms)

	for _, asked := range []string{"", "project:cerrado:read project:cerrado:land"} {
		resp, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = asked })
		if oe != nil {
			t.Fatalf("%q: %v", asked, oe)
		}
		scopes := strings.Fields(resp.Scope)
		for _, s := range scopes {
			if s == "project:cerrado:land" || s == "all:land" {
				t.Fatalf("%q: land entero en %q", asked, resp.Scope)
			}
		}
		if !strings.Contains(resp.Scope, "project:cerrado:land:v1") || len(resp.Frenos) == 0 {
			t.Fatalf("%q: %q %+v", asked, resp.Scope, resp.Frenos)
		}
		// El token se ata al proyecto de jig aunque su único `land` sea de un tronco.
		x.verify(t, resp.AccessToken)
	}
	// Con un jigd que no lo entiende, como antes.
	understands = false
	resp, oe := x.exchange(raw, nil)
	if oe != nil || !strings.Contains(resp.Scope+" ", "project:cerrado:land ") {
		t.Fatalf("jigd viejo: %q %v", resp.Scope, oe)
	}
	// A la persona no la limita.
	understands = true
	resp, oe = x.exchange(x.pat(t, x.person, x.person, perms), nil)
	if oe != nil || strings.Contains(resp.Scope, ":land:") {
		t.Fatalf("persona: %q %v", resp.Scope, oe)
	}
}
