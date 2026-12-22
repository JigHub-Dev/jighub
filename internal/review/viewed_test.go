package review_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

func TestViewedFiles(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(slug string) conv.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		return conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: slug}
	}
	proj, other := mk("jighub"), mk("acuario")
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	beto, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	svc := review.New(q, conv.New(pool, q))

	h1 := review.DiffHash(review.FileDiff{Op: "modify", Path: "a.go", Added: 1, Removed: 1, Diff: "@@ -1 +1 @@\n-x\n+y\n"})
	h2 := review.DiffHash(review.FileDiff{Op: "modify", Path: "a.go", Added: 1, Removed: 1, Diff: "@@ -1 +1 @@\n-x\n+z\n"})
	if len(h1) != 32 || h1 == h2 || h1 != review.DiffHash(review.FileDiff{Op: "modify", Path: "a.go", Added: 1, Removed: 1, Diff: "@@ -1 +1 @@\n-x\n+y\n"}) {
		t.Fatalf("hash: %q %q", h1, h2)
	}
	// «ab» + «c» no se confunde con «a» + «bc».
	if review.DiffHash(review.FileDiff{Path: "ab", OldPath: "c"}) == review.DiffHash(review.FileDiff{Path: "a", OldPath: "bc"}) {
		t.Fatal("el hash debe separar los campos")
	}

	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "a.go", h1, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "b/c.go", h1, true); err != nil {
		t.Fatal(err)
	}
	// Marcar dos veces no duplica; el hash nuevo reemplaza al viejo.
	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "a.go", h2, true); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Viewed(ctx, proj, ana.ID, 3)
	if err != nil || len(got) != 2 || got["a.go"] != h2 || got["b/c.go"] != h1 {
		t.Fatalf("Viewed: %v %v", got, err)
	}
	if n, _ := svc.ViewedCount(ctx, proj, ana.ID, 3); n != 2 {
		t.Fatalf("ViewedCount = %d", n)
	}
	// Es por persona, por proyecto y por @N.
	if got, _ := svc.Viewed(ctx, proj, beto.ID, 3); len(got) != 0 {
		t.Fatalf("beto no ve lo de ana: %v", got)
	}
	if got, _ := svc.Viewed(ctx, other, ana.ID, 3); len(got) != 0 {
		t.Fatalf("otro proyecto: %v", got)
	}
	if n, _ := svc.ViewedCount(ctx, proj, ana.ID, 4); n != 0 {
		t.Fatalf("otro @N: %d", n)
	}
	// Desmarcar quita solo ese archivo, y desmarcar uno que no estaba no falla.
	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "a.go", "", false); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "nada.go", "", false); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Viewed(ctx, proj, ana.ID, 3); len(got) != 1 || got["b/c.go"] != h1 {
		t.Fatalf("tras desmarcar: %v", got)
	}
	if err := svc.SetViewed(ctx, proj, ana.ID, 3, "", h1, true); !errors.Is(err, review.ErrBadPath) {
		t.Fatalf("ruta vacía: %v", err)
	}
}
