package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Un mantenedor de la organización administra equipos, pero no puede usarlos para darse (o dar) un acceso que no tiene.
func TestEquipoNoDaMasDeLoQueSeTiene(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, err := e.svc.CreateProject(ctx, e.alta(e.owner), e.org, "secreto", "Secreto", "", "secreto", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "nucleo", "Núcleo", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), p, team.ID, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}

	az := authz.New(e.q)
	for _, handle := range []string{e.maint.Handle, e.reader.Handle} {
		wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, handle), accounts.KindForbidden, "equipo por encima: "+handle)
	}
	for _, u := range []store.User{e.maint, e.reader} {
		if az.Can(ctx, authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p)) {
			t.Fatalf("%s no debía ver el proyecto privado", u.Handle)
		}
	}

	// Con menos de lo que da el equipo sigue sin poder; con lo mismo, sí.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), p, e.maint.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, e.reader.Handle), accounts.KindForbidden, "mantenedor no reparte dueño")
	if err := e.svc.SetProjectTeamRole(ctx, e.caller(e.owner), p, team.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, e.caller(e.maint), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatalf("con el rol del equipo o más, puede sumar: %v", err)
	}
}
