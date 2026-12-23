package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// Comentar, reportar estados y apuntar despliegues ya no se pueden pedir en una política de CI porque el canje no los convierte
// en nada. Las políticas que ya los tenían siguen igual: se pausan, se reactivan, se confirman y canjean como antes.
func TestCIPoliticaAnteriorConPermisosSinEfecto(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	ana := c.caller(c.person)
	pol := c.policy(t, nil)
	old := func(perms ...authz.Action) {
		t.Helper()
		var list []string
		for _, p := range perms {
			list = append(list, string(p))
		}
		if _, err := c.pool.Exec(ctx, "UPDATE trust_policies SET permissions = $2 WHERE id = $1", pol.ID, list); err != nil {
			t.Fatal(err)
		}
	}
	none := []authz.Action{authz.ProjectComment, authz.ProjectChecks, authz.ProjectDeploy}

	old(append(none, authz.ProjectRead, authz.ProjectLand)...)
	if err := c.acc.SetCITrustEnabled(ctx, ana, c.target(), pol.ID, false); err != nil {
		t.Fatalf("pausar: %v", err)
	}
	if err := c.acc.SetCITrustEnabled(ctx, ana, c.target(), pol.ID, true); err != nil {
		t.Fatalf("reactivar: %v", err)
	}
	if err := c.acc.ConfirmCITrust(ctx, ana, c.target(), pol.ID); err != nil {
		t.Fatalf("confirmar: %v", err)
	}
	resp, oe := c.swap(c.tok(t, nil), nil)
	if oe != nil {
		t.Fatalf("una política anterior debe seguir canjeando: %v", oe)
	}
	if cl := c.verify(t, resp.AccessToken); cl.Scope != "project:cerrado:land project:cerrado:read" {
		t.Errorf("alcance: %q", cl.Scope)
	}

	// Solos no dan nada, ni hacia jigd ni en el registro.
	old(none...)
	if resp, oe := c.swap(c.tok(t, nil), nil); oe == nil {
		t.Errorf("hacia jigd no deberían dar nada: %q", resp.Scope)
	}
	if resp, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Audience = c.ex.RegistryAudience() }); oe == nil {
		t.Errorf("en el registro no deberían dar nada: %q", resp.Scope)
	}
}
