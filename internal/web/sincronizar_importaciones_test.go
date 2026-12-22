package web_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Ataque: lo que alguien está importando en su organización no aparece mientras tanto en la de la instalación, que lo leería.
func TestSincronizarNoRegistraLoQueSeImporta(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `DELETE FROM projects WHERE jigd_project = 'jig'`)
	if _, err := e.q.CreateImport(ctx, store.CreateImportParams{ID: uuid.New(), OrgID: org.ID, SourceUrl: "https://git.example.com/a/b.git",
		History: true, Slug: "jig", Name: "jig", Visibility: "private", JigdProject: "jig"}); err != nil {
		t.Fatal(err)
	}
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
