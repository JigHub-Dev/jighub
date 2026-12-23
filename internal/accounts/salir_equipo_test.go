package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Cada persona puede irse de su equipo; nadie saca por esa vía a otra ni alguien de fuera toca nada.
func TestSalirDeUnEquipo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleContributor)
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RemoveTeamMember(ctx, e.caller(e.outsider), e.org, team.ID, e.reader.ID), accounts.KindForbidden, "quien es de fuera no quita a nadie")
	wantKind(t, e.svc.RemoveTeamMember(ctx, e.caller(e.outsider), e.org, team.ID, e.outsider.ID), accounts.KindForbidden, "quien es de fuera no sale de lo ajeno")
	if err := e.svc.RemoveTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	if authz.New(e.q).Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(p)) {
		t.Fatal("al salir pierde lo que el equipo daba")
	}
	wantKind(t, e.svc.RemoveTeamMember(ctx, e.caller(e.reader), e.org, team.ID, e.reader.ID), accounts.KindNotFound, "ya no está")
}
