package tokens_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestOffHoursAgentKeepsReadButNotLand(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	x.ex.Frenos = []tokens.Freno{tokens.FrenoHorario(x.q)}
	if err := x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	// Solo un día, y no es hoy.
	other := (time.Now().UTC().Weekday() + 3) % 7
	if err := x.q.AgentHoursPut(ctx, store.AgentHoursPutParams{AgentID: x.agent.ID, Timezone: "Etc/UTC", Days: 1 << other, FromMin: 0, ToMin: 0}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand}
	raw := x.pat(t, x.agent, x.person, perms)

	for _, asked := range []string{"", "project:cerrado:read project:cerrado:land"} {
		resp, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = asked })
		if oe != nil {
			t.Fatalf("%q: %v", asked, oe)
		}
		if !strings.Contains(resp.Scope, "project:cerrado:read") || strings.Contains(resp.Scope, ":land") {
			t.Fatalf("%q: alcance %q", asked, resp.Scope)
		}
		if len(resp.Frenos) == 0 || resp.Frenos[0].Until == nil || !strings.Contains(resp.Frenos[0].Reason, "Vuelve a poder") {
			t.Fatalf("%q: frenos %+v", asked, resp.Frenos)
		}
	}
	// Si solo pide entrar, el error dice por qué y cuándo.
	if _, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = "project:cerrado:land" }); oe == nil || !strings.Contains(oe.Desc, "horario") {
		t.Fatalf("solo land: %v", oe)
	}
	// A la persona no la frena.
	resp, oe := x.exchange(x.pat(t, x.person, x.person, perms), nil)
	if oe != nil || !strings.Contains(resp.Scope, "project:cerrado:land") || len(resp.Frenos) != 0 {
		t.Fatalf("persona: %+v %v", resp, oe)
	}
}
