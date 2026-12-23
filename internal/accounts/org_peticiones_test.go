package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Una organización que no se ve contesta igual que una que no existe, se pida, se retire o se busque.
func TestPedirEntrarNoDescubreLoPrivado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "oculta", "Oculta", true); err != nil {
		t.Fatal(err)
	}
	who := e.caller(e.outsider)
	_, none := e.svc.OrgForAccessRequest(ctx, who, "noexiste")
	wantKind(t, none, accounts.KindNotFound, "la que no existe")
	for name, err := range map[string]error{
		"abrirla": func() error { _, err := e.svc.OrgForAccessRequest(ctx, who, "oculta"); return err }(),
		"pedir":   e.svc.RequestOrgAccess(ctx, who, "oculta", ""),
		"retirar": e.svc.WithdrawOrgAccessRequest(ctx, who, "oculta"),
	} {
		wantKind(t, err, accounts.KindNotFound, name)
		if err != nil && err.Error() != none.Error() {
			t.Errorf("%s: %q delata que existe (la inexistente dice %q)", name, err, none)
		}
	}
}

// Se pide lo que se ve y para sí; contesta un dueño, y aceptar suma a la organización.
func TestPedirEntrarEnUnaOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	wantKind(t, e.svc.RequestOrgAccess(ctx, e.caller(e.reader), e.org.Slug, ""), accounts.KindConflict, "quien ya es de ella")
	if err := e.svc.RequestOrgAccess(ctx, e.caller(e.outsider), e.org.Slug, "para ayudar"); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RequestOrgAccess(ctx, e.caller(e.outsider), e.org.Slug, ""), accounts.KindConflict, "dos pendientes")
	for name, who := range map[string]store.User{"quien pide": e.outsider, "un lector": e.reader, "quien mantiene": e.maint} {
		if _, err := e.svc.OrgAccessRequests(ctx, e.caller(who), e.org); err == nil {
			t.Errorf("%s ve la lista", name)
		}
	}
	rows, err := e.svc.OrgAccessRequests(ctx, e.caller(e.owner), e.org)
	if err != nil || len(rows) != 1 || rows[0].Note != "para ayudar" {
		t.Fatalf("lista: %+v %v", rows, err)
	}
	for name, who := range map[string]store.User{"quien pide": e.outsider, "quien mantiene": e.maint} {
		if _, err := e.svc.ApproveOrgAccessRequest(ctx, e.caller(who), e.org, rows[0].ID, ""); err == nil {
			t.Errorf("%s aceptó", name)
		}
		if _, err := e.svc.RejectOrgAccessRequest(ctx, e.caller(who), e.org, rows[0].ID); err == nil {
			t.Errorf("%s rechazó", name)
		}
	}
	if _, err := e.svc.ApproveOrgAccessRequest(ctx, e.caller(e.owner), e.org, rows[0].ID, authz.RoleOwner); err == nil {
		t.Error("aceptar nombró dueño")
	}
	// En la nube tampoco hace falta una invitación: ya dijo que sí al pedirlo.
	e.svc.EnterpriseAdminOnly = true
	if _, err := e.svc.ApproveOrgAccessRequest(ctx, e.caller(e.owner), e.org, rows[0].ID, ""); err != nil {
		t.Fatal(err)
	}
	role, err := authz.New(e.q).OrgRole(ctx, authz.ActorOf(e.outsider), e.org.ID)
	if err != nil || role != authz.RoleReader {
		t.Errorf("rol = %v %v", role, err)
	}
	if rows, _ := e.svc.OrgAccessRequests(ctx, e.caller(e.owner), e.org); len(rows) != 0 {
		t.Error("la petición sigue pendiente")
	}
}
