package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (e *env) external(t *testing.T) []accounts.Outside {
	t.Helper()
	rows, _, err := e.svc.OutsideCollaborators(context.Background(), e.caller(e.owner), e.org, 1)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestColaboradoresExternosSoloDuenos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	// Los miembros con rol en un proyecto no salen; quien no es miembro, sí.
	rows := e.external(t)
	if len(rows) != 1 || rows[0].Handle != "fuera" || len(rows[0].Access) != 1 || rows[0].Access[0].Slug != "web" {
		t.Fatalf("externos: %+v", rows)
	}
	role := rows[0].Access[0].RoleID
	for _, u := range []store.User{e.maint, e.reader, e.outsider} {
		c := e.caller(u)
		_, _, err := e.svc.OutsideCollaborators(ctx, c, e.org, 1)
		wantKind(t, err, accounts.KindForbidden, u.Handle+" lee los externos")
		_, err = e.svc.ExportOutside(ctx, c, e.org)
		wantKind(t, err, accounts.KindForbidden, u.Handle+" descarga los externos")
		wantKind(t, e.svc.RemoveOutsideRole(ctx, c, e.org, e.outsider.ID, role), accounts.KindForbidden, u.Handle+" quita un acceso")
		wantKind(t, e.svc.RemoveOutside(ctx, c, e.org, e.outsider.ID), accounts.KindForbidden, u.Handle+" quita todo")
	}
	if len(e.external(t)) != 1 {
		t.Fatal("alguien sin permiso le quitó el acceso")
	}
	// A un miembro no se le saca por aquí.
	wantKind(t, e.svc.RemoveOutside(ctx, e.caller(e.owner), e.org, e.maint.ID), accounts.KindConflict, "quitar a un miembro como externo")
}

func TestColaboradoresExternosNoCruzanOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.CreateProject(ctx, e.caller(e.admin), other, "ajeno", "Ajeno", "", "ajeno", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.admin), p, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if rows := e.external(t); len(rows) != 0 {
		t.Fatalf("salen externos de otra organización: %+v", rows)
	}
	// El dueño de acme no ve ni toca los de «otra».
	_, _, err = e.svc.OutsideCollaborators(ctx, e.caller(e.owner), other, 1)
	wantKind(t, err, accounts.KindForbidden, "leer los de otra organización")
	wantKind(t, e.svc.RemoveOutside(ctx, e.caller(e.owner), other, e.outsider.ID), accounts.KindForbidden, "quitar en otra organización")
	// Ni con el id de un acceso ajeno en la suya.
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	rows, _, err := e.svc.OutsideCollaborators(ctx, e.caller(e.admin), other, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("externos de otra: %v %+v", err, rows)
	}
	wantKind(t, e.svc.RemoveOutsideRole(ctx, e.caller(e.owner), e.org, e.outsider.ID, rows[0].Access[0].RoleID), accounts.KindNotFound, "acceso de otra organización")
	// Quitarle todo en acme no toca lo de «otra».
	if err := e.svc.RemoveOutside(ctx, e.caller(e.owner), e.org, e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := e.q.CountDirectRolesInOrg(ctx, store.CountDirectRolesInOrgParams{OrgID: other.ID, UserID: e.outsider.ID}); err != nil || n != 1 {
		t.Fatalf("acceso en la otra organización: %d %v", n, err)
	}
}

func TestQuitarUnColaboradorExternoCortaDeVerdad(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetProjectUserRole(ctx, e.caller(e.owner), e.proj, "fuera", authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	can := func() bool {
		return authz.New(e.q).Can(ctx, authz.ActorOf(e.outsider), authz.ProjectRead, authz.ProjectRes(e.proj))
	}
	if !can() {
		t.Fatal("con rol tenía que leer el proyecto privado")
	}
	if _, _, err := e.svc.CreateProjectInvitation(ctx, e.caller(e.owner), e.proj, authz.RoleReader, "para otro"); err != nil {
		t.Fatal(err)
	}
	links, _, err := e.svc.OutsideInvites(ctx, e.caller(e.owner), e.org)
	if err != nil || len(links) != 1 || links[0].Slug != "web" {
		t.Fatalf("enlaces de proyecto pendientes: %v %+v", err, links)
	}
	if err := e.svc.RemoveOutside(ctx, e.caller(e.owner), e.org, e.outsider.ID); err != nil {
		t.Fatal(err)
	}
	if can() {
		t.Error("sigue leyendo el proyecto")
	}
	if links, _, err := e.svc.OutsideInvites(ctx, e.caller(e.owner), e.org); err != nil || len(links) != 0 {
		t.Errorf("quitar todo anula los enlaces sin usar: %v %+v", err, links)
	}
	if len(e.external(t)) != 0 {
		t.Error("sigue en la lista")
	}
	if !contains(e.auditActions(t), audit.OutsideRemoved+":ok") {
		t.Errorf("sin auditoría: %v", e.auditActions(t))
	}
	wantKind(t, e.svc.RemoveOutside(ctx, e.caller(e.owner), e.org, e.outsider.ID), accounts.KindNotFound, "quitar dos veces")
}
