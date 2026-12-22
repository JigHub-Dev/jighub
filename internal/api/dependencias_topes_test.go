package api_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/deps/osv"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

type muchos struct{ low, high int } // fallos de example.com/x: los leves y los graves

func (m muchos) Match(_ context.Context, _ string, refs []osv.Ref) (map[osv.Ref][]osv.Vuln, error) {
	out := map[osv.Ref][]osv.Vuln{}
	for _, r := range refs {
		for i := range m.low {
			out[r] = append(out[r], osv.Vuln{ID: fmt.Sprintf("GO-LEVE-%05d", i), Severity: "low"})
		}
		for i := range m.high {
			out[r] = append(out[r], osv.Vuln{ID: fmt.Sprintf("GO-GRAVE-%05d", i), Severity: "high"})
		}
	}
	return out, nil
}

func (muchos) Synced(context.Context) (map[string]time.Time, error) {
	return map[string]time.Time{"Go": time.Unix(1, 0)}, nil
}

type roto struct{ big bool }

func (r *roto) ReadFile(context.Context, string, uint64, string, int64) ([]byte, jigd.CatInfo, error) {
	if r.big {
		return nil, jigd.CatInfo{}, &jigd.ContentTooLarge{}
	}
	return []byte("module a\n\ngo 1.24\n\nrequire example.com/x v1.0.0\n"), jigd.CatInfo{}, nil
}

// Los avisos tienen tope (se quedan los más graves y se dice cuántos sobran, solo a quien puede verlos), un archivo que deja de
// leerse no cierra los suyos y un descartado no se borra por el tope.
func TestDependenciasTopeDeAvisos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	file, found := &roto{}, muchos{low: 10}
	svc := &deps.Service{Q: f.q, Pool: f.pool, JD: file, Authz: authz.New(f.q)}
	svc.Base = func(store.Querier) deps.Base { return found }
	f.a.SetTools(api.Tools{Deps: svc})
	tronco := func(tx int64) {
		t.Helper()
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: tx, Touches: []byte(`[{"path":"go.mod","op":"add","size":1}]`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, $2, $2)
			ON CONFLICT (project_id) DO UPDATE SET indexed_tip = $2, touch_tip = $2`, f.pub.ID, tx); err != nil {
			t.Fatal(err)
		}
		if err := svc.Compute(ctx, f.pub); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM deps_alert WHERE project_id = $1 AND `+where, f.pub.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	tronco(1) // diez leves caben
	if n := count(`true`); n != 10 {
		t.Fatalf("avisos: %d", n)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE deps_alert SET dismissed_at = now(), dismiss_reason = 'no aplica' WHERE project_id = $1 AND vuln_id = 'GO-LEVE-00000'`, f.pub.ID); err != nil {
		t.Fatal(err)
	}

	found = muchos{low: 10, high: deps.MaxAlerts - 4} // entran los graves: de los nueve leves abiertos solo caben cuatro
	tronco(2)
	if n := count(`dismissed_at IS NULL AND resolved_at IS NULL`); n != deps.MaxAlerts {
		t.Errorf("abiertos: %d", n)
	}
	if n := count(`severity = 'high'`); n != deps.MaxAlerts-4 {
		t.Errorf("graves: %d", n)
	}
	if n := count(`severity = 'low' AND dismissed_at IS NULL`); n != 4 {
		t.Errorf("leves abiertos: %d", n)
	}
	if n := count(`dismiss_reason = 'no aplica' AND resolved_at IS NULL`); n != 1 {
		t.Errorf("el descartado: %d", n)
	}
	const status = "/api/v1/projects/acme/abierto/dependencies/status"
	lander := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, obj, _ := f.send("GET", status, lander, ""); code != 200 || obj["omitted_alerts"] != float64(5) {
		t.Errorf("estado para quien ve los avisos: %d %v", code, obj["omitted_alerts"])
	}
	if code, obj, _ := f.send("GET", status, "", ""); code != 200 || obj["omitted_alerts"] != nil {
		t.Errorf("estado anónimo: %d %v", code, obj["omitted_alerts"])
	}

	file.big = true // el go.mod deja de poder leerse
	tronco(3)
	if n := count(`resolved_at IS NOT NULL`); n != 0 {
		t.Errorf("se dieron por resueltos %d avisos de un archivo que no se pudo leer", n)
	}
}
