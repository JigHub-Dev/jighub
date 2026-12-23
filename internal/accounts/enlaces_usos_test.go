package accounts_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un enlace de dos usos deja entrar a dos cuentas distintas, dice quiénes fueron y se gasta; nunca da dueño ni pasa de los
// topes; y quien no puede invitar no ve los enlaces.
func TestEnlaceDeVariosUsos(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	eva, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "eva"})
	if err != nil {
		t.Fatal(err)
	}
	sol, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "sol", DisplayName: "sol"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []accounts.LinkSpec{{Role: authz.RoleOwner}, {Role: authz.RoleReader, Uses: accounts.MaxLinkUses + 1}, {Role: authz.RoleReader, TTL: 31 * 24 * time.Hour}} {
		_, _, err := e.svc.CreateLink(ctx, e.caller(e.owner), e.org, nil, bad)
		wantKind(t, err, accounts.KindInvalid, "enlace fuera de los topes")
	}
	token, inv, err := e.svc.CreateLink(ctx, e.caller(e.owner), e.org, nil, accounts.LinkSpec{Role: authz.RoleReader, Uses: 2})
	if err != nil || inv.CreaCuentas || inv.MaxUses != 2 {
		t.Fatalf("crear: %+v %v", inv, err)
	}
	for _, u := range []store.User{e.outsider, eva} {
		if _, err := e.svc.AcceptInvitation(ctx, e.caller(u), token); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.svc.AcceptInvitation(ctx, e.caller(sol), token)
	wantKind(t, err, accounts.KindNotFound, "tercer uso")
	_, err = e.svc.Links(ctx, e.caller(e.reader), e.org, nil)
	wantKind(t, err, accounts.KindForbidden, "una lectora ve los enlaces")
	rows, err := e.svc.Links(ctx, e.caller(e.owner), e.org, nil)
	if err != nil || len(rows) != 1 || rows[0].Uses != 2 || !rows[0].UsedAt.Valid || strings.Join(rows[0].Joined, ",") != "fuera,eva" {
		t.Errorf("lista: %+v %v", rows, err)
	}
}
