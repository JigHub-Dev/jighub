package index_test

import (
	"context"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// trunk_counts la mantienen disparadores de trunk_index: altas, un @N vuelto a leer y bajas, con nombres sin tope de largo.
func TestTrunkCountsFollowTheTrunk(t *testing.T) {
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
	put := func(tx int64, agent, task string) {
		t.Helper()
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Task: task,
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when string, total int64, agents, tasks map[string][2]int64) {
		t.Helper()
		if n, err := q.CountTrunk(ctx, p.ID); err != nil || n != total {
			t.Errorf("%s: total %d %v, quería %d", when, n, err, total)
		}
		ags, err := q.ListAgentsByUse(ctx, store.ListAgentsByUseParams{ProjectID: p.ID, Limit: 10})
		if err != nil || len(ags) != len(agents) {
			t.Fatalf("%s: agentes %d %v, quería %d", when, len(ags), err, len(agents))
		}
		for _, a := range ags {
			if w := agents[a.Agent]; w != [2]int64{a.Changes, a.LastTx} {
				t.Errorf("%s: agente %.20q = %d, último @%d; quería %v", when, a.Agent, a.Changes, a.LastTx, w)
			}
		}
		ts, err := q.ListTasksByUse(ctx, store.ListTasksByUseParams{ProjectID: p.ID, Limit: 10})
		if err != nil || len(ts) != len(tasks) {
			t.Fatalf("%s: tareas %d %v, quería %d", when, len(ts), err, len(tasks))
		}
		for _, x := range ts {
			if w := tasks[x.Task]; w != [2]int64{x.Changes, x.LastTx} {
				t.Errorf("%s: tarea %.20q = %d, último @%d; quería %v", when, x.Task, x.Changes, x.LastTx, w)
			}
		}
	}
	// Una tarea que no cabe en una clave de índice (y que no se comprime) no rompe la indexación.
	long := make([]byte, 20000)
	for i := range long {
		long[i] = byte('a' + rand.IntN(26))
	}
	big := string(long)
	put(1, "ana", "")
	put(2, "eva", big)
	put(3, "ana", "t")
	put(3, "ana", "t") // repetir el mismo @N no cuenta dos veces
	check("altas", 3, map[string][2]int64{"ana": {2, 3}, "eva": {1, 2}}, map[string][2]int64{big: {1, 2}, "t": {1, 3}})
	put(3, "bea", "")
	check("releído", 3, map[string][2]int64{"ana": {1, 1}, "bea": {1, 3}, "eva": {1, 2}}, map[string][2]int64{big: {1, 2}})
	if _, err := pool.Exec(ctx, "DELETE FROM trunk_index WHERE project_id = $1 AND tx = 3", p.ID); err != nil {
		t.Fatal(err)
	}
	check("una baja", 2, map[string][2]int64{"ana": {1, 1}, "eva": {1, 2}}, map[string][2]int64{big: {1, 2}})
	if err := q.PurgeTrunkIndex(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	check("sin índice", 0, map[string][2]int64{}, map[string][2]int64{})
}
