package issues_test

import (
	"context"
	"reflect"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func TestRenombrarMencionesConNombresDeAntes(t *testing.T) {
	text := "fixes equipo/jig#3 y viejo#4, cuadrilla/nuevo#5"
	got := issues.Mentions(text, "nuevo", "cuadrilla", issues.Antes{Orgs: []string{"equipo"}, Slugs: []string{"viejo", "jig"}})
	want := []issues.Mention{{Number: 3, Fixes: true}, {Number: 4, Fixes: true}, {Number: 5, Fixes: true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestRenombrarAsignarYCerrarConNombresDeAntes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "anita", ID: e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "ana", Subject: e.ana.ID, RenamedBy: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RenameProjectSlug(ctx, store.RenameProjectSlugParams{NewSlug: "taller", ID: e.proj.ID, OrgID: e.proj.OrgID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenameRedirect(ctx, store.AddRenameRedirectParams{OrgID: e.proj.OrgID, Slug: "jighub", ProjectID: &e.proj.ID}); err != nil {
		t.Fatal(err)
	}
	cp := e.cp
	cp.Slug = "taller"

	if err := e.svc.Assign(ctx, cp, 1, conv.User(e.ana.ID, "anita"), "@ana"); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.Load(ctx, cp, 1)
	if err != nil || len(got.Assignees) != 1 || got.Assignees[0].Name != "anita" {
		t.Fatalf("asignada con el nombre de antes: %+v %v", got.Assignees, err)
	}
	if now := e.svc.CurrentAssignees(ctx, issues.Template{Assignees: []string{"@ana"}}); len(now.Assignees) != 1 || now.Assignees[0] != "anita" {
		t.Errorf("plantilla: %v", now.Assignees)
	}
	list, err := e.svc.Cierres(ctx, cp, e.ana, "fixes jighub#1 y equipo/taller#1")
	if err != nil || len(list) != 1 || list[0].Number != 1 {
		t.Fatalf("cierres: %+v %v", list, err)
	}
}

// `autor:`, `asignado:` y `menciona:` con el nombre de antes encuentran lo mismo, también en una búsqueda guardada.
func TestRenombrarFiltrosConElNombreDeAntes(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Uno", Body: "mira @beto", Assignees: []string{"beto"}}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []struct {
		who      store.User
		old, now string
	}{{e.ana, "ana", "anita"}, {beto, "beto", "alberto"}} {
		if _, err := e.q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: u.now, ID: u.who.ID}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.RenameSignatures(ctx, store.RenameSignaturesParams{NewHandle: u.now, UserID: u.who.ID, OldHandle: u.old}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: u.old, Subject: u.who.ID, RenamedBy: &u.who.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string]int{
		"autor:ana": 1, "autor:anita": 1, "autor:@ana,nadie": 1, "-autor:ana": 0,
		"asignado:beto": 1, "-asignado:beto": 0, "menciona:beto": 1, "participa:beto": 1, "autor:nadie": 0,
	} {
		got, err := e.svc.All(ctx, e.cp, issues.ParseQuery(query), 10)
		if err != nil || len(got) != want {
			t.Errorf("%q: %d (%v), se esperaban %d", query, len(got), err, want)
		}
	}
	found, _, err := issues.Matching(ctx, e.q, e.ana.ID, e.cp, issues.ParseQuery("autor:ana asignado:beto"), 10)
	if err != nil || len(found) != 1 {
		t.Errorf("búsqueda guardada: %+v %v", found, err)
	}
}
