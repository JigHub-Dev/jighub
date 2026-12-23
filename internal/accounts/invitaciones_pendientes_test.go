package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Ver y anular las invitaciones sin contestar pide ser dueña de esa organización y, con un token, org.invites.
func TestLasInvitacionesPendientesSonDeQuienInvita(t *testing.T) {
	e, v := nube(t)
	ctx := context.Background()
	if err := e.svc.AddMember(ctx, e.caller(e.owner), e.org, v.Handle, authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	id := e.pendiente(t, v)
	for what, c := range map[string]accounts.Caller{"mantenedor": e.caller(e.maint), "de fuera": e.caller(e.outsider), "la invitada": e.caller(v),
		"token sin marcar": e.conToken(e.owner, authz.OrgSettings)} {
		_, err := e.svc.PendingInvites(ctx, c, e.org)
		wantKind(t, err, accounts.KindForbidden, "ver: "+what)
		wantKind(t, e.svc.RevokeMemberInvite(ctx, c, e.org, id), accounts.KindForbidden, "anular: "+what)
	}
	other := e.otraOrg(t)
	_, err := e.svc.PendingInvites(ctx, e.conToken(e.owner, authz.OrgInvites), other)
	wantKind(t, err, accounts.KindForbidden, "las de otra organización")
	marked := e.conToken(e.owner, authz.OrgInvites)
	rows, err := e.svc.PendingInvites(ctx, marked, e.org)
	if err != nil || len(rows) != 1 || rows[0].Handle != v.Handle {
		t.Fatalf("pendientes: %+v %v", rows, err)
	}
	if err := e.svc.RevokeMemberInvite(ctx, marked, e.org, id); err != nil {
		t.Fatal(err)
	}
	if e.pendientes(t, v) != 0 {
		t.Error("sigue pendiente")
	}
}
