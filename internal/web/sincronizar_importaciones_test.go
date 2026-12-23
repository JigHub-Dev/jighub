package web_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// Ataque: lo que quedó de una importación a medias en una organización no aparece en la de la instalación, que lo leería.
func TestSincronizarNoRegistraLoQueSeImporta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `DELETE FROM projects WHERE jigd_project = 'jig'`)
	// La fila como la dejó una versión anterior: nada la escribe ya, pero el nombre sigue apartado.
	e.sql(t, `INSERT INTO project_imports (org_id, source_url, history, slug, name, visibility, jigd_project)
		VALUES ($1, 'https://git.example.com/a/b.git', true, 'jig', 'jig', 'private', 'jig')`, org.ID)
	registrados := func() int {
		e.srv.Resync(ctx)
		return e.cuenta(t, `SELECT count(*) FROM projects WHERE jigd_project = 'jig'`)
	}
	for _, state := range []string{"queued", "awaiting_key", "cloning", "importing", "registering"} {
		e.sql(t, `UPDATE project_imports SET state = $1`, state)
		if n := registrados(); n != 0 {
			t.Fatalf("importación en %s: la sincronización lo registró (%d)", state, n)
		}
	}
	// Sin `jigd_done_at` pudo quedar escrito en jig igual: la respuesta se perdió.
	for _, state := range []string{"failed", "canceled"} {
		for _, done := range []string{"now()", "NULL"} {
			e.sql(t, `UPDATE project_imports SET state = $1, jigd_done_at = `+done, state)
			if n := registrados(); n != 0 {
				t.Fatalf("importación en %s (jigd_done_at %s): se registró (%d)", state, done, n)
			}
		}
	}
	e.sql(t, `DELETE FROM project_imports`)
	if n := registrados(); n != 1 {
		t.Fatalf("sin importación que lo tenga, se registra: %d", n)
	}
}
