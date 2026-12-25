package tokens_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/topesagente"
)

// El token de un agente lleva sus topes con los nombres que lee jig; el de una persona, no.
func TestElTokenDelAgenteLlevaSusTopes(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	limits := &topesagente.Service{Q: x.q}
	x.ex.Caps = limits.TokenCaps
	if err := x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.agent.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := limits.Save(ctx, x.agent.ID, x.person.ID, topesagente.Limits{PerHour: 2, MaxFiles: 5}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectLand}
	claims := func(raw string) map[string]any {
		t.Helper()
		resp, oe := x.exchange(raw, nil)
		if oe != nil {
			t.Fatal(oe)
		}
		x.verify(t, resp.AccessToken)
		payload, err := base64.RawURLEncoding.DecodeString(strings.Split(resp.AccessToken, ".")[1])
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(payload, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	bot := x.pat(t, x.agent, x.person, perms)
	if got := claims(bot); got["max_changes_per_hour"] != float64(2) || got["max_files_per_change"] != float64(5) {
		t.Errorf("topes en el token del agente: %v", got)
	}
	// Recién reanudado, la hora la mira solo jighub; el tope de archivos sigue.
	if err := limits.Resume(ctx, x.agent.ID); err != nil {
		t.Fatal(err)
	}
	if got := claims(bot); got["max_changes_per_hour"] != nil || got["max_files_per_change"] != float64(5) {
		t.Errorf("tras reanudar: %v", got)
	}
	if got := claims(x.pat(t, x.person, x.person, perms)); got["max_changes_per_hour"] != nil || got["max_files_per_change"] != nil {
		t.Errorf("una persona no tiene topes: %v", got)
	}
}
