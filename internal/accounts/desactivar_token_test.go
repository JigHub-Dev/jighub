package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// La API, MCP y jh llegan con un token: el de quien administra la instalación, con user.notifications y sin recortar, puede
// desactivar y reactivar; sin ese permiso, o el de otra persona, no.
func TestDesactivarConElTokenDeQuienAdministra(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	with := func(c accounts.Caller, perm authz.Action) accounts.Caller {
		c.Actor = c.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{perm: true}})
		return c
	}
	for name, c := range map[string]accounts.Caller{
		"sin el permiso": with(e.caller(e.admin), authz.UserNotifications), // el de antes de instance.manage
		"otra persona":   with(e.caller(e.owner), authz.InstanceManage),
	} {
		if _, err := e.svc.AdminSetDisabled(ctx, c, e.reader.Handle, true); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	admin := with(e.caller(e.admin), authz.InstanceManage)
	if _, err := e.svc.AdminSetDisabled(ctx, admin, e.reader.Handle, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AdminSetDisabled(ctx, admin, e.reader.Handle, false); err != nil {
		t.Fatal(err)
	}
}
