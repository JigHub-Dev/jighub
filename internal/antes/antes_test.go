package antes_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestElNombreDeAntesEsDeQuienLoTuvo(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-antes", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "anita", ID: ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "ana", Subject: ana.ID, RenamedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ana", "Ana", "anita"} {
		if u, err := antes.User(ctx, q, name); err != nil || u.ID != ana.ID {
			t.Errorf("User(%q) = %v %v", name, u.Handle, err)
		}
	}
	if _, err := antes.User(ctx, q, "nadie"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("un nombre que no es de nadie: %v", err)
	}
	got, err := antes.Users(ctx, q, []string{"ana", "anita", "nadie"})
	if err != nil || len(got) != 2 || got["ana"].Handle != "anita" || got["anita"].ID != ana.ID {
		t.Errorf("Users = %v %v", got, err)
	}

	if _, err := q.RenameOrgSlug(ctx, store.RenameOrgSlugParams{NewSlug: "cuadrilla", ID: org.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "org", Slug: "equipo", Subject: org.ID, RenamedBy: &ana.ID}); err != nil {
		t.Fatal(err)
	}
	if names, err := antes.OrgSlugs(ctx, q, org.ID, "cuadrilla"); err != nil || !slices.Equal(names, []string{"cuadrilla", "equipo"}) {
		t.Errorf("OrgSlugs = %v %v", names, err)
	}

	if _, err := q.RenameProjectSlug(ctx, store.RenameProjectSlugParams{NewSlug: "sitio", ID: p.ID, OrgID: org.ID}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenameRedirect(ctx, store.AddRenameRedirectParams{OrgID: org.ID, Slug: "app", ProjectID: &p.ID}); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"app", "sitio"} {
		if got, err := antes.Project(ctx, q, org.ID, slug); err != nil || got.ID != p.ID {
			t.Errorf("Project(%q) = %v %v", slug, got.Slug, err)
		}
	}
	if _, err := antes.Project(ctx, q, org.ID, "nada"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("un proyecto que no existe: %v", err)
	}
}
