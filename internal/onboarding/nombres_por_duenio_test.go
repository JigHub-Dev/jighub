package onboarding_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// El nombre de un proyecto es único dentro de su organización. Dos usan «uno», una privado y otra público: en jig son dos
// proyectos, cada quien ve lo suyo, y renombrar y traspasar miran solo el dueño de destino.
func TestElNombreSoloEsUnicoDentroDeSuDueno(t *testing.T) {
	e := newRLSEnv(t)
	e.svc.Cloud = false // una instalación: en jig el nombre preferido es el corto, sin la organización
	ctx := context.Background()
	az := authz.New(e.q)
	acc := accounts.New(e.svc.Pool, e.svc.Authz)

	mkOrg := func(slug, owner string) (store.Organization, accounts.Caller) {
		t.Helper()
		org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: owner, DisplayName: owner})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		return org, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.8"}
	}
	create := func(c accounts.Caller, org store.Organization, name, visibility string) (store.Project, error) {
		return e.svc.Create(e.ctx, c, onboarding.NewProject{Org: org, Name: name, Visibility: visibility})
	}
	unavailable := func(what string, err error) {
		t.Helper()
		if accounts.KindOf(err) != accounts.KindConflict || !strings.Contains(err.Error(), "no está disponible") {
			t.Errorf("%s: %v", what, err)
		}
	}

	mine, err := e.create("uno")
	if err != nil || mine.JigdProject != "uno" {
		t.Fatalf("el primero: %+v %v", mine, err)
	}
	otra, other := mkOrg("otra", "duena-de-otra")
	theirs, err := create(other, otra, "Uno", authz.VisPublic)
	if err != nil || theirs.Slug != "Uno" || !strings.HasPrefix(theirs.JigdProject, "uno-") {
		t.Fatalf("el mismo nombre en otra organización: %+v %v", theirs, err)
	}
	if az.Can(ctx, other.Actor, authz.ProjectRead, authz.ProjectRes(mine)) || az.Can(ctx, authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(mine)) {
		t.Error("el privado solo lo ve su organización")
	}
	if !az.Can(ctx, authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(theirs)) {
		t.Error("el público lo ve cualquiera")
	}
	_, err = create(e.c, e.org, "UNO", authz.VisPrivate)
	unavailable("repetido en la misma organización", err)

	// Renombrar deja libre el nombre en las demás, no en la propia.
	if _, err := acc.RenameProject(e.ctx, other, theirs, "dos", "Uno"); err != nil {
		t.Fatalf("renombrar: %v", err)
	}
	_, err = create(other, otra, "uno", authz.VisPrivate)
	unavailable("la dirección de antes", err)
	if p, err := create(e.c, e.org, "dos", authz.VisPrivate); err != nil || p.JigdProject != "dos" {
		t.Fatalf("el nombre que otra usa de dirección: %+v %v", p, err)
	}

	// Traspasar: solo cuenta el destino, y el nombre en jig no cambia.
	moved, err := create(e.c, e.org, "tres", authz.VisPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: e.c.Actor.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	_, err = acc.TransferProject(e.ctx, e.c, mine, otra, "uno")
	unavailable("traspasar sobre una dirección ocupada", err)
	if p, err := acc.TransferProject(e.ctx, e.c, moved, otra, "tres"); err != nil || p.JigdProject != "tres" || p.OrgID != otra.ID {
		t.Fatalf("traspasar: %+v %v", p, err)
	}
	third, its := mkOrg("tercera", "duena-de-tercera")
	if p, err := create(its, third, "tres", authz.VisPrivate); err != nil || !strings.HasPrefix(p.JigdProject, "tres-") {
		t.Fatalf("el nombre de jig del traspasado no se repite: %+v %v", p, err)
	}
}
