package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

func TestAccesoDeEquipoAVariosProyectos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "revisores", "Revisores", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{e.proj.ID}
	// Un lector de la organización no administra ningún proyecto.
	_, err = e.svc.BulkTeamProjects(ctx, e.caller(e.reader), e.org, team.ID, ids, authz.RoleMaintainer)
	wantKind(t, err, accounts.KindForbidden, "un lector no reparte acceso")
	_, err = e.svc.BulkTeamProjects(ctx, e.caller(e.owner), e.org, team.ID, ids, authz.RoleOwner)
	wantKind(t, err, accounts.KindInvalid, "en bloque no se da dueño")
	res, err := e.svc.BulkTeamProjects(ctx, e.caller(e.owner), e.org, team.ID, ids, authz.RoleContributor)
	if err != nil || len(res.Done) != 1 {
		t.Fatalf("dar: %v %+v", err, res)
	}
	res, err = e.svc.BulkTeamProjects(ctx, e.caller(e.owner), e.org, team.ID, ids, authz.RoleContributor)
	if err != nil || len(res.Done) != 0 || len(res.Skipped) != 1 {
		t.Fatalf("repetir: %v %+v", err, res)
	}
	res, err = e.svc.BulkTeamProjects(ctx, e.caller(e.owner), e.org, team.ID, ids, "")
	if err != nil || len(res.Done) != 1 {
		t.Fatalf("quitar: %v %+v", err, res)
	}
}

func TestAccesoDeEquipoNoCruzaOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.outsider.Handle, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	theirs, err := e.svc.CreateTeam(ctx, e.caller(e.admin), other, "suyos", "Suyos", "")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "revisores", "Revisores", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{e.proj.ID}
	// Alguien de la otra organización no alcanza el proyecto de acme, ni por su equipo ni por el de acme.
	_, err = e.svc.BulkTeamProjects(ctx, e.caller(e.outsider), e.org, mine.ID, ids, authz.RoleMaintainer)
	wantKind(t, err, accounts.KindForbidden, "desde fuera")
	_, err = e.svc.BulkTeamProjects(ctx, e.caller(e.outsider), other, theirs.ID, ids, authz.RoleMaintainer)
	wantKind(t, err, accounts.KindForbidden, "un proyecto ajeno en su organización")
	// Ni el dueño de acme mete un equipo de fuera en su proyecto.
	_, err = e.svc.BulkTeamProjects(ctx, e.caller(e.owner), e.org, theirs.ID, ids, authz.RoleReader)
	wantKind(t, err, accounts.KindNotFound, "un equipo de otra organización")
}
