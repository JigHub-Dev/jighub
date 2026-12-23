package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Con un token, la auditoría de toda la instalación la lee quien la administra si lo lleva con org.audit.read marcado.
func TestAuditoriaDeInstalacionConToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	with := func(c accounts.Caller, perm authz.Action) accounts.Caller {
		c.Actor = c.Actor.WithToken(authz.TokenScope{Permissions: map[authz.Action]bool{perm: true}})
		return c
	}
	for name, c := range map[string]accounts.Caller{
		"sin el permiso": with(e.caller(e.admin), authz.UserRead),
		"otra persona":   with(e.caller(e.owner), authz.OrgAudit),
	} {
		if _, err := e.svc.SearchAudit(ctx, c, nil, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := e.svc.SearchAudit(ctx, with(e.caller(e.admin), authz.OrgAudit), nil, accounts.AuditFilter{}, 0, 10); err != nil {
		t.Fatal(err)
	}
}
