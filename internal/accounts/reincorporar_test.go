package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Quien se quita puede volver con sus equipos; solo una dueña lo hace y lo ve.
func TestDevolverAUnMiembroQuitado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, p := joinTeam(t, e, "nucleo", authz.RoleContributor)
	if err := e.svc.AddTeamMember(ctx, e.caller(e.owner), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []accounts.Caller{e.caller(e.outsider), e.caller(e.maint), e.caller(e.reader)} {
		_, err := e.svc.RestoreMember(ctx, c, e.org, e.reader.ID)
		wantKind(t, err, accounts.KindForbidden, "solo una dueña devuelve")
		_, err = e.svc.FormerMembers(ctx, c, e.org)
		wantKind(t, err, accounts.KindForbidden, "solo una dueña ve la lista")
	}
	rows, err := e.svc.FormerMembers(ctx, e.caller(e.owner), e.org)
	if err != nil || len(rows) != 1 || rows[0].Handle != e.reader.Handle {
		t.Fatalf("quitados: %+v, %v", rows, err)
	}
	if invited, err := e.svc.RestoreMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil || invited {
		t.Fatalf("devolver: %v %v", invited, err)
	}
	if !authz.New(e.q).Can(ctx, authz.ActorOf(e.reader), authz.ProjectLand, authz.ProjectRes(p)) {
		t.Fatal("vuelve con lo que daba su equipo")
	}
	_, err = e.svc.RestoreMember(ctx, e.caller(e.owner), e.org, e.reader.ID)
	wantKind(t, err, accounts.KindNotFound, "lo guardado se usa una vez")
}

// La dueña de otra organización ni ve ni devuelve a quien se quitó de esta.
func TestDevolverNoCruzaDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), other, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.FormerMembers(ctx, e.caller(e.outsider), e.org)
	wantKind(t, err, accounts.KindForbidden, "la lista de otra organización")
	_, err = e.svc.RestoreMember(ctx, e.caller(e.outsider), e.org, e.reader.ID)
	wantKind(t, err, accounts.KindForbidden, "devolver en otra organización")
	rows, err := e.svc.FormerMembers(ctx, e.caller(e.outsider), other)
	if err != nil || len(rows) != 0 {
		t.Fatalf("en la suya no sale quien se quitó de otra: %+v, %v", rows, err)
	}
	_, err = e.svc.RestoreMember(ctx, e.caller(e.outsider), other, e.reader.ID)
	wantKind(t, err, accounts.KindNotFound, "lo guardado de otra organización no existe aquí")
}
