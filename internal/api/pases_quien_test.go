package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/congelacion"
	"jighub/internal/store"
)

// Un pase pedido no lo aprueba un token, ni un agente que mantiene, ni quien solo contribuye: otra persona que administra.
func TestQuienApruebaUnPase(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	freeze := congelacion.New(f.pool, authz.New(f.q))
	role := func(u store.User, role string) {
		t.Helper()
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	role(f.beto, "contributor")
	role(f.bot, "maintainer")
	w, err := freeze.Create(ctx, f.caller(f.ana), f.priv, congelacion.Input{Ends: time.Now().Add(2 * time.Hour), Reason: "entrega"})
	if err != nil {
		t.Fatal(err)
	}
	asked, err := freeze.RequestPass(ctx, f.caller(f.ana), f.priv, w.ID, "arreglo urgente")
	if err != nil {
		t.Fatal(err)
	}
	refused := func(who string, c accounts.Caller) {
		t.Helper()
		if _, err := freeze.ApprovePass(ctx, c, f.priv, asked.ID); accounts.KindOf(err) != accounts.KindForbidden {
			t.Fatalf("%s: %v", who, err)
		}
	}
	refused("contribuyente", f.caller(f.beto))
	refused("agente que mantiene", f.caller(f.bot))
	role(f.beto, "maintainer")
	withToken := f.caller(f.beto)
	withToken.Actor.Token = &authz.TokenScope{}
	refused("con token", withToken)
	if _, err := freeze.ApprovePass(ctx, f.caller(f.beto), f.priv, asked.ID); err != nil {
		t.Fatalf("otra persona que administra: %v", err)
	}
	if _, err := freeze.ApprovePass(ctx, f.caller(f.beto), f.priv, asked.ID); accounts.KindOf(err) != accounts.KindNotFound {
		t.Fatalf("dos veces: %v", err)
	}
}
