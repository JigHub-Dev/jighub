package accounts_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Con un token, la auditoría de toda la instalación la lee quien la administra si lleva marcados org.audit.read e instance.manage.
func TestAuditoriaDeInstalacionConToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	with := func(c accounts.Caller, perms ...authz.Action) accounts.Caller {
		marked := map[authz.Action]bool{}
		for _, p := range perms {
			marked[p] = true
		}
		c.Actor = c.Actor.WithToken(authz.TokenScope{Permissions: marked})
		return c
	}
	for name, c := range map[string]accounts.Caller{
		"sin el permiso": with(e.caller(e.admin), authz.UserRead),
		"sin el cargo":   with(e.caller(e.admin), authz.OrgAudit),
		"otra persona":   with(e.caller(e.owner), authz.OrgAudit, authz.InstanceManage),
	} {
		if _, err := e.svc.SearchAudit(ctx, c, nil, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := e.svc.SearchAudit(ctx, with(e.caller(e.admin), authz.OrgAudit), nil, accounts.AuditFilter{}, 0, 10)
	if err == nil || !strings.Contains(err.Error(), "Administrar la instalación") {
		t.Errorf("el «no» no dice qué falta: %v", err)
	}
	if _, err := e.svc.SearchAudit(ctx, with(e.caller(e.admin), authz.OrgAudit, authz.InstanceManage), nil, accounts.AuditFilter{}, 0, 10); err != nil {
		t.Fatal(err)
	}
}
