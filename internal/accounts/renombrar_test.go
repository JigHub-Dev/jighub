package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestRenombrarOrganizacionPideDuenoYReservaElNombre(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)

	_, err := e.svc.RenameOrg(ctx, e.caller(e.maint), e.org, "acme-lab", "acme")
	wantKind(t, err, accounts.KindForbidden, "un mantenedor no cambia el nombre")
	agente := owner
	agente.Actor.Kind = "agent"
	_, err = e.svc.RenameOrg(ctx, agente, e.org, "acme-lab", "acme")
	wantKind(t, err, accounts.KindForbidden, "un agente tampoco")
	_, err = e.svc.RenameOrg(ctx, owner, e.org, "acme-lab", "otra cosa")
	wantKind(t, err, accounts.KindInvalid, "hay que escribir el nombre de ahora")
	_, err = e.svc.RenameOrg(ctx, owner, e.org, "ajustes", "acme")
	wantKind(t, err, accounts.KindInvalid, "un nombre reservado")

	out, err := e.svc.RenameOrg(ctx, owner, e.org, "acme-lab", "acme")
	if err != nil {
		t.Fatal(err)
	}
	if out.Slug != "acme-lab" || out.ID != e.org.ID || out.Name != "Acme" {
		t.Fatalf("quedó mal: %+v", out)
	}
	if former, ok := accounts.FormerOrg(ctx, e.q, "acme"); !ok || former.ID != e.org.ID {
		t.Error("la dirección de antes no lleva a la organización")
	}
	for _, slug := range []string{"acme", "ac-me"} {
		if _, err := e.svc.CreateOrg(ctx, e.caller(e.admin), slug, "Otra", false); err == nil {
			t.Errorf("%q se pudo registrar: está reservado", slug)
		}
	}
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "acme", DisplayName: "x"}); err == nil {
		t.Error("una cuenta tomó el nombre de antes de la organización")
	}
	if !contains(e.auditActions(t), "org.renamed:ok") {
		t.Error("sin auditoría")
	}
	if _, err := e.svc.RenameOrg(ctx, owner, out, "acme", "acme-lab"); err != nil {
		t.Fatalf("quien lo dejó puede volver: %v", err)
	}
	if _, ok := accounts.FormerOrg(ctx, e.q, "acme"); ok {
		t.Error("con el nombre de vuelta no hay nada que redirigir")
	}
}

func TestRenombrarOrganizacionDeLaInstalacionYFreno(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)

	e.svc.InstallOrg = "acme"
	_, err := e.svc.RenameOrg(ctx, owner, e.org, "acme-lab", "acme")
	wantKind(t, err, accounts.KindConflict, "la de la instalación no cambia")
	e.svc.InstallOrg = ""

	org := e.org
	for _, name := range []string{"uno-acme", "dos-acme", "tres-acme"} {
		if org, err = e.svc.RenameOrg(ctx, owner, org, name, org.Slug); err != nil {
			t.Fatal(err)
		}
	}
	_, err = e.svc.RenameOrg(ctx, owner, org, "cuatro-acme", org.Slug)
	wantKind(t, err, accounts.KindRate, "el cuarto en 30 días")
}

func TestRenombrarCuentaConSuEspacio(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.svc.OpenOrgCreation = true
	if err := e.svc.CreatePersonalSpace(ctx, e.reader, "203.0.113.7"); err != nil {
		t.Fatal(err)
	}
	space, err := e.q.GetOrgBySlug(ctx, "lector")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.RenameOrg(ctx, e.caller(e.reader), space, "otro-espacio", "lector")
	wantKind(t, err, accounts.KindConflict, "el espacio personal cambia con la cuenta")

	_, err = e.svc.RenameAccount(ctx, e.caller(e.reader), "dueno", "lector")
	wantKind(t, err, accounts.KindInvalid, "un nombre reservado")
	_, err = e.svc.RenameAccount(ctx, e.caller(e.reader), "mante", "lector")
	wantKind(t, err, accounts.KindConflict, "el de otra cuenta")

	u, err := e.svc.RenameAccount(ctx, e.caller(e.reader), "leonor", "@lector")
	if err != nil {
		t.Fatal(err)
	}
	if u.Handle != "leonor" || u.ID != e.reader.ID {
		t.Fatalf("quedó mal: %+v", u)
	}
	moved, err := e.q.GetOrg(ctx, space.ID)
	if err != nil || moved.Slug != "leonor" {
		t.Fatalf("el espacio no cambió: %v %q", err, moved.Slug)
	}
	if former, ok := accounts.FormerUser(ctx, e.q, "lector"); !ok || former.ID != u.ID {
		t.Error("el nombre de antes no lleva a la cuenta")
	}
	if former, ok := accounts.FormerOrg(ctx, e.q, "lector"); !ok || former.ID != space.ID {
		t.Error("la dirección de antes no lleva al espacio")
	}
	if err := accounts.CheckNewHandle(ctx, e.q, "lector"); err == nil {
		t.Error("el nombre de antes se ofrece a un alta")
	}
	if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "lector", DisplayName: "x"}); err == nil {
		t.Error("otra cuenta tomó el nombre de antes")
	}
}

func TestRenombrarProyectoConservaElNombreEnJigYReservaLaDireccion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.caller(e.owner)

	_, err := e.svc.RenameProject(ctx, e.caller(e.maint), e.proj, "sitio", "web")
	wantKind(t, err, accounts.KindForbidden, "dueña del proyecto pero no de la organización")
	_, err = e.svc.RenameProject(ctx, owner, e.proj, "tableros", "web")
	wantKind(t, err, accounts.KindInvalid, "esa dirección es de los tableros")
	_, err = e.svc.RenameProject(ctx, owner, e.proj, "web", "web")
	wantKind(t, err, accounts.KindInvalid, "es el que ya tiene")

	p, err := e.svc.RenameProject(ctx, owner, e.proj, "sitio", "web")
	if err != nil {
		t.Fatal(err)
	}
	if p.Slug != "sitio" || p.JigdProject != "web" || p.Name != "Web" {
		t.Fatalf("quedó mal: %+v", p)
	}
	az := authz.New(e.q)
	if to, moved, visible := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.owner)); !moved || !visible || to.ID != p.ID {
		t.Errorf("la dirección de antes: moved=%v visible=%v", moved, visible)
	}
	if _, moved, visible := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.outsider)); !moved || visible {
		t.Errorf("a quien no lo ve no se le dice: moved=%v visible=%v", moved, visible)
	}
	if _, err := e.svc.CreateProject(ctx, e.alta(e.maint), e.org, "web", "Otro", "", "otro", authz.VisPrivate); err == nil {
		t.Error("se ocupó la dirección de antes")
	}
	if _, err := e.svc.RenameProject(ctx, owner, p, "web", "sitio"); err != nil {
		t.Fatalf("puede volver a la suya: %v", err)
	}
	if _, moved, _ := accounts.MovedProject(ctx, e.q, az, e.org.ID, "web", authz.ActorOf(e.owner)); moved {
		t.Error("la dirección de vuelta sigue redirigiendo")
	}
	if !contains(e.auditActions(t), "project.renamed:ok") {
		t.Error("sin auditoría")
	}
}
