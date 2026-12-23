package tokens_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Pedir el alcance con otras mayúsculas da el canónico de lo que ya se alcanza, y nada más: lo ajeno y lo inexistente se rechazan
// igual que escritos en minúsculas.
func TestAlcanceConOtrasMayusculas(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	otra, err := x.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.CreateProjectParams{
		{OrgID: x.org.ID, Slug: "JigHub", Name: "JigHub", JigdProject: "acme.jighub", Visibility: "internal"},
		{OrgID: otra.ID, Slug: "JigHub", Name: "JigHub", JigdProject: "otra.jighub", Visibility: "private"},
	} {
		if _, err := x.q.CreateProject(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand})
	ask := func(s string) (tokens.ExchangeResponse, *tokens.OAuthError) {
		return x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = s })
	}
	resp, oe := ask("project:Acme.JigHub:read project:ACME.jighub:land")
	if oe != nil || x.verify(t, resp.AccessToken).Scope != "project:acme.jighub:land project:acme.jighub:read" {
		t.Fatalf("lo propio: %v %q", oe, resp.Scope)
	}
	for written, name := range map[string]string{"Otra.JigHub": "otra.jighub", "Acme.NoExiste": "acme.noexiste"} {
		_, a := ask("project:" + written + ":read")
		_, b := ask("project:" + name + ":read")
		if a == nil || b == nil || a.Code != "invalid_scope" || a.Code != b.Code || strings.ReplaceAll(a.Desc, written, name) != b.Desc {
			t.Errorf("%s: %v frente a %v", written, a, b)
		}
	}
}
