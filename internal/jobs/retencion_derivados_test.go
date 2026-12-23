package jobs

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// Los símbolos y la autoría de una versión que ya no es la vigente se retiran pasada una semana; los de la vigente y los
// recientes se quedan.
func TestSeRetiraLoDerivadoDeVersionesViejas(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := &symbols.Service{Q: q}
	for _, v := range []struct {
		path string
		tx   uint64
	}{{"a.go", 1}, {"a.go", 2}, {"b.go", 1}} {
		if err := s.IndexContent(ctx, p, v.path, v.tx, []byte("package a\n\nfunc F() {}\n")); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO path_touch (project_id, path, tx, op, size) VALUES ($1, $2, $3, 'modify', 1)`, p.ID, v.path, int64(v.tx))
		if err := q.PutBlame(ctx, store.PutBlameParams{ProjectID: p.ID, Path: v.path, Tx: int64(v.tx), NLines: 0,
			Runs: []byte("[]"), RenamedFrom: []string{}}); err != nil {
			t.Fatal(err)
		}
	}
	count := func(table string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE project_id = $1`, p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func(when string, want int) {
		t.Helper()
		if err := pruneDerived(ctx, q, p.ID); err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"symbol_file", "symbol_def", "blame_cache"} {
			if n := count(table); n != want {
				t.Errorf("%s, %s: %d filas, quería %d", when, table, n, want)
			}
		}
	}
	check("recién calculado", 3)
	exec(`UPDATE symbol_file SET indexed_at = now() - interval '8 days'`)
	exec(`UPDATE blame_cache SET computed_at = now() - interval '8 days'`)
	check("pasada la semana", 2) // se va a.go@1; quedan a.go@2 y b.go@1
}
