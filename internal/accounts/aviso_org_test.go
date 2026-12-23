package accounts_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func TestAvisoDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	for _, c := range []accounts.Caller{e.caller(e.maint), e.caller(e.outsider), e.conToken(e.owner, authz.OrgRead)} {
		_, err := e.svc.SetOrgNotice(ctx, c, e.org, "hola", 0)
		wantKind(t, err, accounts.KindForbidden, "sin ser dueño, o con un token sin el permiso")
	}
	_, err := e.svc.SetOrgNotice(ctx, e.caller(e.owner), e.org, strings.Repeat("a", 301), 0)
	wantKind(t, err, accounts.KindInvalid, "demasiado largo")
	_, err = e.svc.SetOrgNotice(ctx, e.caller(e.owner), e.org, "hola", 31)
	wantKind(t, err, accounts.KindInvalid, "demasiados días")

	put, err := e.svc.SetOrgNotice(ctx, e.caller(e.owner), e.org, "  El viernes\nno se une nada  ", 2)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := e.svc.OrgNotice(ctx, e.caller(e.reader), e.org)
	if err != nil || !ok || got.ID != put.ID || got.Text != "El viernes no se une nada" {
		t.Fatalf("un miembro lo lee: %+v %v %v", got, ok, err)
	}
	// Quien no es miembro no lo ve, tampoco la dueña de otra organización.
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, "fuera", authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	_, _, err = e.svc.OrgNotice(ctx, e.caller(e.outsider), e.org)
	wantKind(t, err, accounts.KindForbidden, "quien no es miembro")
	wantKind(t, e.svc.ClearOrgNotice(ctx, e.caller(e.outsider), e.org), accounts.KindForbidden, "ni lo quita")

	// Con el permiso marcado, la dueña también lo publica con un token.
	if _, err := e.svc.SetOrgNotice(ctx, e.conToken(e.owner, authz.OrgRead, authz.OrgAnnounce), e.org, "otro", 0); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ClearOrgNotice(ctx, e.caller(e.owner), e.org); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.svc.OrgNotice(ctx, e.caller(e.reader), e.org); err != nil || ok {
		t.Fatalf("quitado: %v %v", ok, err)
	}
}
