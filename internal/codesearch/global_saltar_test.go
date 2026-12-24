package codesearch

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
)

// El índice solo descarta un proyecto cuando tiene todo su texto y nada puede coincidir.
func TestSaltarProyectosSinCoincidencias(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	var org, id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ($1, 'Equipo') RETURNING id`, "o"+uuid.NewString()[:8]).Scan(&org); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'jig', 'jig', 'jig') RETURNING id`, org).Scan(&id); err != nil {
		t.Fatal(err)
	}
	none := func(literal string) bool {
		t.Helper()
		got, err := noneCanMatch(ctx, pool, id, litNeed(literal, false))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if none("ausente") {
		t.Error("sin índice no se sabe")
	}
	content := "package a\n"
	if err := save(ctx, pool, id, "h1", &content, int64(len(content)), "", true); err != nil {
		t.Fatal(err)
	}
	state := func(bytes int64) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO code_index_state (project_id, tx, text_bytes) VALUES ($1, 1, $2)
			ON CONFLICT (project_id) DO UPDATE SET text_bytes = EXCLUDED.text_bytes`, id, bytes); err != nil {
			t.Fatal(err)
		}
	}
	state(int64(len(content)))
	if !none("ausente") || none("package") || none("ab") {
		t.Error("solo se salta lo que no puede coincidir")
	}
	state(MaxProjectBytes())
	if none("ausente") {
		t.Error("cerca del tope puede faltar texto")
	}
}
