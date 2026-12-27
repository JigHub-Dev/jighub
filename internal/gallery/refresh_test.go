package gallery_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/gallery"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// El refresco con un jigd de verdad y la base bajo RLS, como corre en la cola en modo cloud.
func TestRefresh(t *testing.T) {
	admin := dbtest.Pool(t)
	srv := jigdtest.Start(t)
	jd := jigd.New(srv.Socket)
	app := dbtest.CloudPool(t, admin)
	q := store.New(app)
	ctx := rls.Maintenance(context.Background(), "prueba: trabajo de la cola")
	com := community.New(app, q)

	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	name := srv.NewProject(map[string]string{
		"README.md":       "# Demo\n\n![ci](https://img.shields.io/badge/x)\n\nAgrupa los cambios de un enjambre. Sin más.\n\n![banner](docs/banner.svg)\n",
		"docs/banner.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="400"/>`,
	})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "demo", Name: "demo", JigdProject: name, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	row := func() store.ProjectGallery {
		t.Helper()
		g, err := q.GetProjectGallery(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	refresh := func() bool {
		t.Helper()
		done, err := gallery.Refresh(ctx, q, com, jd, p)
		if err != nil {
			t.Fatal(err)
		}
		return done
	}
	indexAll := func() {
		t.Helper()
		if _, _, err := index.Refresh(ctx, q, jd, p); err != nil {
			t.Fatal(err)
		}
		if _, _, err := index.RefreshPaths(ctx, q, jd, p, 0); err != nil {
			t.Fatal(err)
		}
	}

	// Sin índice ya tiene fila, hundida y sin nada inventado.
	if !refresh() {
		t.Fatal("un proyecto sin índice debía tener fila")
	}
	if g := row(); !g.Sunk || g.Tip != 0 || g.Summary != "" || g.Image != "" || g.ChangedAt.Valid {
		t.Fatalf("sin índice: %+v", g)
	}
	if refresh() {
		t.Error("sin cambios y recién calculada no se repite")
	}

	tx := srv.Land(name, "", "primer land", map[string]string{"main.go": "package main\n"})
	indexAll()
	if !refresh() {
		t.Fatal("el índice avanzó")
	}
	g := row()
	if g.Summary != "Agrupa los cambios de un enjambre." || g.Image != "docs/banner.svg" || g.Sunk || g.Tip != int64(tx) || !g.ChangedAt.Valid || g.Score <= 0 {
		t.Fatalf("tras el land: %+v", g)
	}

	// La última corrida en rojo la hunde, pero solo al recalcular (cada hora aunque el tronco no se mueva).
	if _, err := admin.Exec(context.Background(), `INSERT INTO verify_runs (project_id, run_ms, ok, scope, tip, duration_ms) VALUES ($1, $2, false, 'full', $3, 1)`,
		p.ID, time.Now().UnixMilli(), int64(tx)); err != nil {
		t.Fatal(err)
	}
	if refresh() {
		t.Error("antes de una hora no se recalcula")
	}
	if _, err := admin.Exec(context.Background(), `UPDATE project_gallery SET computed_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	if !refresh() || !row().Sunk {
		t.Fatalf("en rojo debía quedar hundida: %+v", row())
	}

	// Si @verde ya cubre esa corrida (se revirtió y no hizo falta otra), no la hunde.
	if _, err := admin.Exec(context.Background(), `INSERT INTO project_now (project_id, red, green, tip, busy, idle, approvals, held, read_at)
		VALUES ($1, false, $2, $2, 0, 0, 0, 0, now())`, p.ID, int64(tx)); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(context.Background(), `UPDATE project_gallery SET computed_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	if !refresh() || row().Sunk {
		t.Fatalf("con la roja superada no se hunde: %+v", row())
	}

	// Otra organización no ve ni toca la fila.
	other, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetProjectGallery(rls.WithOrg(context.Background(), other.ID), p.ID); err == nil {
		t.Error("otra organización lee la fila")
	}
}
