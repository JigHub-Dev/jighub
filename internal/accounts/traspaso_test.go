package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// otraOrgConRol crea «otra», donde «dueno» tiene ese rol.
func (e *env) otraOrgConRol(t *testing.T, role authz.Role) store.Organization {
	t.Helper()
	ctx := context.Background()
	o, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), o, "dueno", role); err != nil {
		t.Fatal(err)
	}
	if role == authz.RoleOwner {
		if err := e.svc.AnswerOwnership(ctx, e.caller(e.owner), o, true); err != nil {
			t.Fatal(err)
		}
	}
	return o
}

func (e *env) reads(u store.User, p store.Project) bool {
	return authz.New(e.q).Can(context.Background(), authz.ActorOf(u), authz.ProjectRead, authz.ProjectRes(p))
}

func TestTraspasoPideSerDuenoDelOrigenYPoderCrearEnElDestino(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	sinPermiso := e.otraOrgConRol(t, authz.RoleReader)

	_, err := e.svc.TransferProject(ctx, e.caller(e.maint), e.proj, sinPermiso, "web")
	wantKind(t, err, accounts.KindForbidden, "dueña del proyecto pero no de la organización")
	_, err = e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, sinPermiso, "web")
	wantKind(t, err, accounts.KindForbidden, "lector en el destino no trae proyectos")

	agente := e.caller(e.owner)
	agente.Actor.Kind = "agent"
	_, err = e.svc.TransferProject(ctx, agente, e.proj, sinPermiso, "web")
	wantKind(t, err, accounts.KindForbidden, "un agente no traspasa")

	p, err := e.q.GetProjectByID(ctx, e.proj.ID)
	if err != nil || p.OrgID != e.org.ID {
		t.Fatalf("se movió sin permiso: %v %v", p.OrgID, err)
	}
}

func TestTraspasoQuitaLoDelOrigenConservaLoPersonalYReservaElNombre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	team, err := e.svc.CreateTeam(ctx, owner, e.org, "nucleo", "Núcleo", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddTeamMember(ctx, owner, e.org, team.ID, "lector"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectTeamRole(ctx, owner, e.proj, team.ID, authz.RoleMaintainer); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetProjectUserRole(ctx, owner, e.proj, "fuera", authz.RoleReader); err != nil {
		t.Fatal(err)
	}
	if !e.reads(e.reader, e.proj) {
		t.Fatal("antes del traspaso el miembro de la organización debía verlo")
	}
	otra := e.otraOrgConRol(t, authz.RoleMaintainer)

	_, err = e.svc.TransferProject(ctx, owner, e.proj, otra, "otro nombre")
	wantKind(t, err, accounts.KindInvalid, "hay que escribir el nombre")

	p, err := e.svc.TransferProject(ctx, owner, e.proj, otra, "web")
	if err != nil {
		t.Fatal(err)
	}
	if p.OrgID != otra.ID || p.Slug != "web" || p.JigdProject != e.proj.JigdProject {
		t.Fatalf("quedó mal: %+v", p)
	}
	if e.reads(e.reader, p) {
		t.Error("el acceso por organización y por equipo del origen sigue valiendo")
	}
	if !e.reads(e.outsider, p) || !e.reads(e.maint, p) {
		t.Error("se perdió un acceso dado persona a persona")
	}
	if !e.reads(e.owner, p) {
		t.Error("quien lo trajo se quedó fuera")
	}
	roles, err := e.q.ListTransferLostTeams(ctx, p.ID)
	if err != nil || len(roles) != 0 {
		t.Errorf("quedan equipos del origen en el proyecto: %v %v", roles, err)
	}

	az := authz.New(e.q)
	if _, moved, visible := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.outsider)); !moved || !visible {
		t.Error("quien puede verlo debe seguir la dirección de antes")
	}
	if _, moved, visible := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.reader)); !moved || visible {
		t.Error("a quien no puede verlo no se le enseña a dónde fue")
	}
	if _, _, visible := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.Anonymous()); visible {
		t.Error("un proyecto privado no se enseña a un anónimo")
	}
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "web", "Web 2", "", "web-2", authz.VisPrivate); err == nil {
		t.Error("otro proyecto ocupó la dirección de antes")
	}
	// Ya no es dueño de la organización que lo tiene: no lo devuelve por su cuenta.
	_, err = e.svc.TransferProject(ctx, owner, p, e.org, "web")
	wantKind(t, err, accounts.KindForbidden, "mantenedor del destino no lo saca")
}

func TestTraspasoDeVueltaLiberaLaDireccionYLoInternoQuedaPrivado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)
	interno, err := e.svc.SetVisibility(ctx, owner, e.proj, authz.VisInternal)
	if err != nil {
		t.Fatal(err)
	}
	otra := e.otraOrgConRol(t, authz.RoleOwner)
	p, err := e.svc.TransferProject(ctx, owner, interno, otra, "web")
	if err != nil {
		t.Fatal(err)
	}
	if p.Visibility != authz.VisPrivate {
		t.Errorf("lo interno debe llegar privado y llegó %s", p.Visibility)
	}
	back, err := e.svc.TransferProject(ctx, owner, p, e.org, "web")
	if err != nil {
		t.Fatal(err)
	}
	az := authz.New(e.q)
	if _, moved, _ := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.owner)); moved {
		t.Error("al volver, su dirección de antes deja de ser una redirección")
	}
	if to, moved, visible := accounts.MovedProject(ctx, e.q, az, otra.ID, "web", authz.ActorOf(e.owner)); !moved || !visible || to.ID != back.ID {
		t.Error("la dirección del paso intermedio debe llevar a la de ahora")
	}
}

func TestTraspasoRechazaNombreOcupadoEnElDestino(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	otra := e.otraOrgConRol(t, authz.RoleOwner)
	if _, err := e.svc.CreateProject(ctx, e.alta(e.owner), otra, "web", "Otra web", "", "web-otra", authz.VisPrivate); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.TransferProject(ctx, e.caller(e.owner), e.proj, otra, "web")
	wantKind(t, err, accounts.KindConflict, "el destino ya tiene ese nombre")
}
