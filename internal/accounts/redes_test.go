package accounts_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func TestParseNetworks(t *testing.T) {
	got, err := accounts.ParseNetworks(" 203.0.113.7, 198.51.100.77/24\r\n::ffff:203.0.113.7\n2001:db8::/32 ")
	if want := []string{"203.0.113.7/32", "198.51.100.0/24", "2001:db8::/32"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("%v %v", got, err)
	}
	if got, err = accounts.ParseNetworks("\n  \n"); err != nil || len(got) != 0 {
		t.Errorf("vacía: %v %v", got, err)
	}
	var many strings.Builder
	for i := range authz.MaxNetworks + 1 {
		many.WriteString("10.0." + strconv.Itoa(i) + ".1\n")
	}
	for _, bad := range []string{"hola", "0.0.0.0/0", "::/0", many.String(), strings.Repeat("x", 20<<10)} {
		if _, err := accounts.ParseNetworks(bad); accounts.KindOf(err) != accounts.KindInvalid {
			t.Errorf("%.30q: %v", bad, err)
		}
	}
}

func TestRedesPermisosYNoQuedarseFuera(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	saved := func() []string {
		t.Helper()
		got, err := accounts.NetworksOfOrg(ctx, e.q, e.org)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const mine = "203.0.113.0/24" // e.caller guarda desde 203.0.113.7

	wantKind(t, e.svc.SetOrgNetworks(ctx, e.caller(e.maint), e.org, mine), accounts.KindForbidden, "quien no es dueño")
	tok := e.caller(e.owner)
	tok.Actor = tok.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{authz.OrgRead: true}})
	wantKind(t, e.svc.SetOrgNetworks(ctx, tok, e.org, mine), accounts.KindForbidden, "con un token")
	wantKind(t, e.svc.SetOrgNetworks(ctx, e.caller(e.owner), e.org, "198.51.100.0/24"), accounts.KindInvalid, "me dejaría fuera")
	blind := e.caller(e.owner)
	blind.IP = ""
	wantKind(t, e.svc.SetOrgNetworks(ctx, blind, e.org, mine), accounts.KindInvalid, "sin saber la dirección")
	if len(saved()) != 0 {
		t.Fatalf("nada de eso se guarda: %v", saved())
	}

	if err := e.svc.SetOrgNetworks(ctx, e.caller(e.owner), e.org, mine); err != nil || !slices.Equal(saved(), []string{mine}) {
		t.Fatalf("guardar: %v %v", err, saved())
	}
	if !contains(e.auditActions(t), "org.networks.changed:ok") {
		t.Errorf("auditoría: %v", e.auditActions(t))
	}

	_, err := e.svc.RemoveOrgNetworks(ctx, e.caller(e.owner), "acme")
	wantKind(t, err, accounts.KindForbidden, "la retirada es de la administración de la instalación")
	if _, err = e.svc.RemoveOrgNetworks(ctx, e.caller(e.admin), "acme"); err != nil || len(saved()) != 0 {
		t.Fatalf("la administración la quita: %v %v", err, saved())
	}
	_, err = e.svc.RemoveOrgNetworks(ctx, e.caller(e.admin), "acme")
	wantKind(t, err, accounts.KindConflict, "ya no había límite")
}

// La orden del servidor (`jighub admin redes-quitar`): con el rol de la aplicación y la RLS encendida, como en la nube, quita
// solo la de la organización pedida y la apunta como hecha desde la terminal.
func TestRedesQuitarDesdeElServidor(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const mine = "203.0.113.0/24" // e.caller guarda desde 203.0.113.7

	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "beta", "Beta", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []store.Organization{e.org, other} {
		if err := e.svc.SetOrgNetworks(ctx, e.caller(e.admin), o, mine); err != nil {
			t.Fatal(err)
		}
	}

	app := dbtest.CloudPool(t, e.pool)
	server := accounts.New(app, authz.New(store.New(app)))
	terminal := rls.Maintenance(ctx, "órdenes de administración en la terminal")

	_, _, err = server.RemoveOrgNetworksFromServer(terminal, "no-existe")
	wantKind(t, err, accounts.KindNotFound, "organización que no existe")

	org, before, err := server.RemoveOrgNetworksFromServer(terminal, "acme")
	if err != nil || org.ID != e.org.ID || !slices.Equal(before, []string{mine}) {
		t.Fatalf("quitar: %v %v %v", org.Slug, before, err)
	}
	for _, c := range []struct {
		org  store.Organization
		want []string
	}{{e.org, nil}, {other, []string{mine}}} {
		if got, err := accounts.NetworksOfOrg(ctx, e.q, c.org); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: quedan %v (%v), se esperaba %v", c.org.Slug, got, err, c.want)
		}
	}

	_, _, err = server.RemoveOrgNetworksFromServer(terminal, "acme")
	wantKind(t, err, accounts.KindConflict, "sin regla")

	var total, ok int
	if err := e.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE org_id = $1 AND actor_id IS NULL
		AND actor_kind = 'system' AND detail->>'via' = 'terminal' AND detail->'antes' = jsonb_build_array($2::text))
		FROM audit_events WHERE action = 'org.networks.removed_by_admin'`, e.org.ID, mine).Scan(&total, &ok); err != nil {
		t.Fatal(err)
	}
	if total != 1 || ok != 1 {
		t.Errorf("auditoría: %d apuntes, %d como se esperaba", total, ok)
	}
}
