package db_test

import (
	"context"
	"testing"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Al actualizar (20261238990000), lo que ya había no sale de golpe por los trabajos por reloj nuevos: la revisión de accesos,
// el recordatorio de despliegues y el aviso de tareas sin quien las tome cuentan desde la actualización.
func TestAlActualizarLosRelojesCuentanDesdeHoy(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO organizations (slug, name, created_at) VALUES ('antigua', 'Antigua', now() - interval '200 days')`)
	exec(`INSERT INTO projects (org_id, slug, name, jigd_project) SELECT id, 'p', 'p', 'antigua-p' FROM organizations WHERE slug = 'antigua'`)
	exec(`INSERT INTO environments (project_id, org_id, name) SELECT id, org_id, 'produccion' FROM projects WHERE jigd_project = 'antigua-p'`)
	exec(`INSERT INTO deployments (project_id, org_id, environment_id, tx, state, created_at)
SELECT project_id, org_id, id, 1, 'pedido', now() - interval '200 days' FROM environments`)
	exec(`INSERT INTO issues (project_id, org_id, number, title, author_kind, author_name)
SELECT id, org_id, 1, 'Vieja', 'user', 'ana' FROM projects WHERE jigd_project = 'antigua-p'`)
	exec(`INSERT INTO issue_queue (issue_id, project_id, org_id, added_at) SELECT id, project_id, org_id, now() - interval '200 days' FROM issues`)

	exec(`DELETE FROM goose_db_version WHERE version_id = 20261238990000`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	for nombre, sql := range map[string]string{
		"organización sin fecha de recordatorio": `SELECT count(*) FROM organizations o LEFT JOIN org_access_reviews r ON r.org_id = o.id
WHERE o.slug = 'antigua' AND coalesce(r.reminded_at, o.created_at) <= now() - interval '1 hour'`,
		"despliegue que se recordaría ya": `SELECT count(*) FROM deployments WHERE state = 'pedido' AND coalesce(reminded_at, created_at) <= now() - interval '1 hour'`,
		"tarea vieja sin contar":          `SELECT count(*) FROM issue_queue WHERE unmatched_told IS NULL`,
	} {
		var n int
		if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s: %d", nombre, n)
		}
	}
}
