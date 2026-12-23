package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func TestEditarUnEquipo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, "pagos", "Pagos", "antes")
	if err != nil {
		t.Fatal(err)
	}
	name, desc, empty := "Cobros", "después", " "
	wantKind(t, e.svc.EditTeam(ctx, e.caller(e.reader), e.org, team.ID, &name, nil), accounts.KindForbidden, "quien solo lee")
	wantKind(t, e.svc.EditTeam(ctx, e.conToken(e.maint, authz.OrgSettings), e.org, team.ID, &name, nil), accounts.KindForbidden, "token sin marcar")
	wantKind(t, e.svc.EditTeam(ctx, e.caller(e.maint), e.org, team.ID, &empty, nil), accounts.KindInvalid, "nombre vacío")
	other := e.otraOrg(t)
	wantKind(t, e.svc.EditTeam(ctx, e.caller(e.maint), other, team.ID, &name, nil), accounts.KindForbidden, "desde otra organización")
	if err := e.svc.EditTeam(ctx, e.conToken(e.maint, authz.OrgTeams), e.org, team.ID, nil, &desc); err != nil {
		t.Fatal(err)
	}
	got, err := e.q.GetTeam(ctx, team.ID)
	if err != nil || got.Name != "Pagos" || got.Description != desc || got.Slug != "pagos" {
		t.Fatalf("lo que no se manda se queda: %+v %v", got, err)
	}
}
