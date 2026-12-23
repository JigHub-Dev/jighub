package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Un token limitado a unos proyectos no canjea `all:<op>`, aunque hoy esos sean todos los de jig: alcanzaría el que se cree
// después de firmar.
func TestAllNoParaUnTokenAcotado(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	x.ex.JigdProjects = func(context.Context) ([]string, error) { return []string{"abierto"}, nil }
	if err := x.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: x.person.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	limited := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand}, x.pub)
	for _, asked := range []string{"", "all:read", "all:land"} {
		resp, oe := x.exchange(limited, func(r *tokens.ExchangeRequest) { r.Scope = asked })
		if oe != nil {
			t.Fatalf("pide %q: %v", asked, oe)
		}
		want := map[string]string{"": "project:abierto:land project:abierto:read", "all:read": "project:abierto:read", "all:land": "project:abierto:land"}[asked]
		if got := x.verify(t, resp.AccessToken).Scope; got != want {
			t.Errorf("pide %q: %q", asked, got)
		}
	}
	// Sin límite y con la casilla, quien administra lo sigue recibiendo.
	whole := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.InstanceManage})
	resp, oe := x.exchange(whole, func(r *tokens.ExchangeRequest) { r.Scope = "all:read" })
	if oe != nil {
		t.Fatal(oe)
	}
	if got := x.verify(t, resp.AccessToken).Scope; got != "all:read" {
		t.Errorf("sin límite: %q", got)
	}
}
