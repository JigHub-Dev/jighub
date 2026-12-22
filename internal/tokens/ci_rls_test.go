package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// En la nube el canje de CI calcula el alcance viendo solo la organización de la política. El nombre de jig es de toda la
// instalación: uno que otra organización tiene en duda tampoco entra en el token.
func TestCINombreEnDudaEnOtraOrganizacionConRLS(t *testing.T) {
	c := newCIEnv(t)
	c.policy(t, nil)
	ctx := context.Background()

	app := dbtest.CloudPool(t, c.pool)
	q := store.New(app)
	az := authz.New(q)
	ex := tokens.NewExchanger(tokens.New(app, az), c.keys, az, q, issuer, []string{aud})
	ex.CI = c.cli
	swap := func() (tokens.ExchangeResponse, *tokens.OAuthError) {
		return ex.Exchange(rls.Maintenance(ctx, "prueba: /oauth/token"), tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: c.tok(t, nil),
			SubjectTokenType: tokens.TypeJWT, Audience: aud, Org: c.org.Slug, Project: c.priv.Slug, IP: "198.51.100.8"})
	}
	before, oe := swap()
	if oe != nil {
		t.Fatalf("sin nada en duda el canje funciona: %v", oe)
	}
	if got := c.verify(t, before.AccessToken).Scope; got != "project:cerrado:land project:cerrado:read" {
		t.Fatalf("alcance de partida: %q", got)
	}

	other, err := c.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	twin, err := c.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "gemelo", Name: "Gemelo", JigdProject: c.priv.JigdProject, Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := c.q.HoldProject(ctx, store.HoldProjectParams{ID: twin.ID, JigdProject: twin.JigdProject, SeenMs: 1}); err != nil || n != 1 {
		t.Fatalf("poner en duda: %d %v", n, err)
	}

	after, oe := swap()
	if oe == nil {
		t.Fatalf("el nombre está en duda y aun así entra en el token: %q", c.verify(t, after.AccessToken).Scope)
	}
}
