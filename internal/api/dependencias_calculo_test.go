package api_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/deps/osv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type archivos map[uint64]string // contenido del go.mod en cada @N

func (a archivos) ReadFile(_ context.Context, _ string, tx uint64, _ string, _ int64) ([]byte, jigd.CatInfo, error) {
	return []byte(a[tx]), jigd.CatInfo{}, nil
}

type fallos struct{ version string } // la única versión de example.com/x con fallo

func (f fallos) Match(_ context.Context, _ string, refs []osv.Ref) (map[osv.Ref][]osv.Vuln, error) {
	out := map[osv.Ref][]osv.Vuln{}
	for _, r := range refs {
		if r.Name == "example.com/x" && r.Version == f.version {
			out[r] = []osv.Vuln{{ID: "GO-2026-0001", Summary: "Fallo de prueba", Severity: "high", FixedIn: "1.1.0"}}
		}
	}
	return out, nil
}

func (f fallos) Synced(context.Context) (map[string]time.Time, error) {
	return map[string]time.Time{"Go": time.Unix(1, 0)}, nil
}

// De punta a punta sin jig ni red: se lee el go.mod del tronco, se abre el aviso, se avisa una vez y al subir la versión se cierra.
func TestDependenciasCalculo(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mod := func(version string) string {
		return "module acme/cerrado\n\ngo 1.24\n\nrequire example.com/x " + version + "\n"
	}
	files := archivos{1: mod("v1.0.0"), 2: mod("v1.1.0")}
	var bad string
	svc := &deps.Service{Q: f.q, Pool: f.pool, JD: files, Authz: authz.New(f.q), Hub: notify.New(f.q, nil, nil)}
	svc.Base = func(store.Querier) deps.Base { return fallos{version: bad} }
	f.a.SetTools(api.Tools{Deps: svc})
	maintainer := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)

	tronco := func(tx int64) {
		t.Helper()
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.priv.ID, Tx: tx, Touches: []byte(`[{"path":"go.mod","op":"add","size":1}]`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, $2, $2)
			ON CONFLICT (project_id) DO UPDATE SET indexed_tip = $2, touch_tip = $2`, f.priv.ID, tx); err != nil {
			t.Fatal(err)
		}
		if err := svc.Compute(ctx, f.priv); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, sql, f.priv.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	const events = `SELECT count(*) FROM events WHERE project_id = $1 AND kind = 'dependencia'`
	const base = "/api/v1/projects/acme/cerrado/dependencies"

	// La versión tal como la escribe el lector de go.mod, para que la base de mentira la reconozca.
	tronco(1)
	if err := f.pool.QueryRow(ctx, `SELECT version FROM deps_package WHERE project_id = $1 AND name = 'example.com/x'`, f.priv.ID).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	for range 2 { // repetir no abre ni avisa otra vez
		if err := svc.Compute(ctx, f.priv); err != nil {
			t.Fatal(err)
		}
	}
	code, obj, arr := f.send("GET", base+"/alerts", maintainer, "")
	if code != 200 || len(arr) != 1 {
		t.Fatalf("avisos: %d %v", code, obj)
	}
	if n := count(events); n != 1 {
		t.Fatalf("eventos tras repetir: %d", n)
	}
	// La notificación nombra el paquete con el fallo: un token sin `project.land` no la recibe.
	named := func(perms ...authz.Action) (n int) {
		t.Helper()
		code, obj, list := f.send("GET", "/api/v1/user/notifications", f.token(t, f.ana, f.ana, perms...), "")
		if code != 200 {
			t.Fatalf("notificaciones: %d %v", code, obj)
		}
		for _, x := range list {
			if x.(map[string]any)["kind"] == string(notify.KindDependency) {
				n++
			}
		}
		return n
	}
	if n := named(authz.UserRead, authz.ProjectRead); n != 0 {
		t.Errorf("un token sin project.land leyó %d avisos de dependencias", n)
	}
	if n := named(authz.UserRead, authz.ProjectLand); n != 1 {
		t.Errorf("un token con project.land ve %d avisos de dependencias", n)
	}
	for _, path := range []string{base, base + "/status", base + "/sbom", base + "/sbom?format=cyclonedx"} {
		if code, obj, _ := f.send("GET", path, maintainer, ""); code != 200 {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
	}

	tronco(2)
	if code, obj, arr := f.send("GET", base+"/alerts", maintainer, ""); code != 200 || len(arr) != 0 {
		t.Fatalf("avisos tras subir la versión: %d %v", code, obj)
	}
	if n := count(`SELECT count(*) FROM deps_alert WHERE project_id = $1 AND resolved_at IS NOT NULL`); n != 1 {
		t.Fatalf("cerrados: %d", n)
	}
}
