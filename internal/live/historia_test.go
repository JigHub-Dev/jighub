package live_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Lo que entró con `jig git upload` queda en el índice como historia traída y se anuncia una sola vez, sin un land por cada @N.
func TestLaHistoriaSubidaSeAnunciaUnaVez(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	now := time.Now().UnixMilli()
	uploaded := func(tx int, sha string) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": "git", "human": "Ana", "kind": map[string]any{"type": "land"},
			"motive": "fixes #1 @bea", "task": jigd.UploadTask, "origin_commit": sha, "time_unix_ms": now}
	}
	f := &fake{records: []any{uploaded(3, "bbbbbbbb"), uploaded(2, "aaaaaaaa"),
		map[string]any{"tx": 1, "agent": "jighub", "kind": map[string]any{"type": "import"}, "motive": "proyecto vacío", "time_unix_ms": now}}}
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	for range 3 {
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	count := func(query string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, query, p.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`SELECT count(*) FROM events WHERE project_id = $1 AND kind = 'land'`); n != 0 {
		t.Errorf("la historia subida no es un land: %d", n)
	}
	if n := count(`SELECT count(*) FROM events WHERE project_id = $1 AND kind = 'historia' AND data->>'from' = '2' AND data->>'to' = '3'`); n != 1 {
		t.Errorf("un aviso por subida: %d", n)
	}
	if n := count(`SELECT count(*) FROM trunk_index WHERE project_id = $1 AND kind = 'land'`); n != 0 {
		t.Errorf("en el índice es historia traída: %d como land", n)
	}
	if n := count(`SELECT count(*) FROM source_commits WHERE project_id = $1`); n != 2 {
		t.Errorf("cada @N subido queda con su confirmación de origen: %d", n)
	}
}

// El `git push` al espejo también trae SHA de origen, pero son cambios nuevos.
func TestUnPushAlEspejoNoEsHistoriaSubida(t *testing.T) {
	sha := "aaaaaaaa"
	push := jigd.Record{Tx: 2, Kind: jigd.Kind{Type: "land"}, OriginCommit: &sha, Task: "push"}
	sinOrigen := jigd.Record{Tx: 3, Kind: jigd.Kind{Type: "land"}, Task: jigd.UploadTask}
	for _, r := range []jigd.Record{push, sinOrigen} {
		if r.Uploaded() || r.IndexKind() != "land" {
			t.Errorf("@%d no es historia subida", r.Tx)
		}
	}
}
