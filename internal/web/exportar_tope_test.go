package web_test

import (
	"context"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Con el dueño pasado de su tope el proyecto entero se puede seguir sacando: es lo que se hace antes de borrarlo para hacer sitio.
func TestExportarProyectoPasadoDelTope(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true,
		SyncAll: true, DataDir: t.TempDir(), OwnerStorageMB: 1}
	d := newDlJigd(t)
	srv, err := web.New(ctx, cfg, pool, d.client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	rc, err := jobs.New(e.pl, e.q, nil, jobs.WithProjectExports(e.srv.ProjectExports()))
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetJobs(rc)
	ana := mustUser(t, e, "ana")
	e.sessionFor(t, ana.ID)
	e.sql(t, `INSERT INTO org_origins (organization_id, created_by, personal) SELECT org_id, $1, false FROM projects WHERE slug = 'jig'
		ON CONFLICT (organization_id) DO UPDATE SET created_by = EXCLUDED.created_by`, ana.ID)
	e.sql(t, `INSERT INTO project_text (project_id, bytes, outside_bytes) SELECT id, 5 << 20, 0 FROM projects WHERE slug = 'jig'
		ON CONFLICT (project_id) DO UPDATE SET bytes = EXCLUDED.bytes`)
	var org string
	if err := e.pl.QueryRow(ctx, `SELECT org_id::text FROM projects WHERE slug = 'jig'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/ajustes/espacio"), 200, "Está en el tope")
	id := e.pedirExportacion(t)
	if state := e.estadoDeExportacion(t, id); state != "ready" {
		t.Fatalf("la exportación quedó %s", state)
	}
}
