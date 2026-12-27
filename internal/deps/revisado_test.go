package deps

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// Sin la base de un ecosistema, o antes de recalcular con ella, el proyecto no cuenta como revisado.
func TestSinSuBaseNoCuentaComoRevisado(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	s := &Service{Q: store.New(pool), Pool: pool}
	var org uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ('organizacion', 'O') RETURNING id`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	p := store.Project{OrgID: org}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', 'p') RETURNING id`, org).Scan(&p.ID); err != nil {
		t.Fatal(err)
	}
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(missing []string) {
		t.Helper()
		st, err := s.Status(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		computed, err := s.Computed(ctx, []uuid.UUID{p.ID})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(st.Missing, missing) || computed[p.ID] != (len(missing) == 0) {
			t.Fatalf("faltan %v (quiero %v), revisado %v", st.Missing, missing, computed[p.ID])
		}
	}
	sql(`INSERT INTO deps_state (project_id, tx) VALUES ($1, 1)`, p.ID)
	sql(`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages) VALUES ($1, 'go.mod', 'Go', 1, 2)`, p.ID)
	check([]string{"Go"})
	sql(`INSERT INTO osv_sync (ecosystem, entries, bytes) VALUES ('Go', 1, 1)`)
	check([]string{"Go"}) // llegó la base, pero los avisos aún no se calcularon con ella
	sql(`UPDATE deps_state SET osv_sync = 'Go=1;npm=1'`)
	check([]string{"Go"}) // cruzado con una descarga de hace años
	sql(`UPDATE deps_state SET osv_sync = 'Go=' || extract(epoch from now())::bigint`)
	check(nil)

	// Archivado ya no se recalcula: vale lo que se comparó, con su fecha y aunque esa base ya no esté; lo nunca comparado, no.
	sql(`UPDATE projects SET archived_at = now()`)
	p.ArchivedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
	sql(`UPDATE deps_state SET osv_sync = 'Go=1000000'`)
	sql(`DELETE FROM osv_sync`)
	check(nil)
	if st, err := s.Status(ctx, p); err != nil || !st.Archived || st.Database["Go"].Unix() != 1000000 || len(st.Database) != 1 {
		t.Fatalf("archivado: %v, base %v (%v)", st.Archived, st.Database, err)
	}
	sql(`UPDATE deps_state SET osv_sync = 'npm=1000000'`)
	check([]string{"Go"})
}
