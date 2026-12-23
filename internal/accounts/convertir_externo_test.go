package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Convertir en externo conserva lo que daban sus equipos y quita la pertenencia; nadie de fuera ni sin ser dueña lo hace.
func TestConvertirEnExterno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleContributor)
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct {
		c    accounts.Caller
		what string
	}{{e.caller(e.outsider), "quien es de fuera"}, {e.caller(e.maint), "quien no es dueña"}, {e.caller(e.reader), "uno mismo"}} {
		_, err := e.svc.ConvertToOutside(ctx, u.c, e.org, e.reader.ID)
		wantKind(t, err, accounts.KindForbidden, u.what)
	}
	n, err := e.svc.ConvertToOutside(ctx, e.caller(e.owner), e.org, e.reader.ID)
	if err != nil || n != 1 {
		t.Fatalf("convertir: %d, %v", n, err)
	}
	az := authz.New(e.q)
	if !az.Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(p)) {
		t.Fatal("conserva el rol que le daba el equipo")
	}
	if az.Can(ctx, authz.ActorOf(e.reader), authz.OrgTeamParticipate, authz.OrgRes(e.org.ID)) {
		t.Fatal("ya no es de la organización")
	}
	_, err = e.svc.ConvertToOutside(ctx, e.caller(e.owner), e.org, e.reader.ID)
	wantKind(t, err, accounts.KindNotFound, "ya no es miembro")
}
