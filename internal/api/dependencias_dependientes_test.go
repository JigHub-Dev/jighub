package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// GET …/dependencies/dependents: sale el proyecto que tiene el módulo en su go.mod; el privado, solo para quien lo lee.
func TestDependientesAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mod := map[string]string{"go.mod": "module example.com/lib\n"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: mod}}})
	f.a.SetTools(api.Tools{JD: fj.Client, Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	raw, _ := json.Marshal([]map[string]any{{"path": "go.mod", "op": "add", "size": len(mod["go.mod"])}})
	if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: f.pub.ID, IndexedTip: 1}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: 1, Touches: raw}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: 1}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, knows_direct) VALUES ($1, 'go.mod', 'Go', 1, 1, true)`,
		`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, since_tx) VALUES ($1, 'go.mod', 'Go', 'example.com/lib', '1.0.0', true, false, 1)`,
	} {
		if _, err := f.pool.Exec(ctx, sql, f.priv.ID); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/projects/acme/abierto/dependencies/dependents"
	ask := func(token string) string {
		t.Helper()
		code, obj, _ := f.send("GET", path, token, "")
		if code != 200 {
			t.Fatalf("%d %v", code, obj)
		}
		b, _ := json.Marshal(obj)
		return string(b)
	}
	if got := ask(f.token(t, f.ana, f.ana, authz.ProjectRead)); !strings.Contains(got, `"acme/cerrado"`) || !strings.Contains(got, `"example.com/lib"`) {
		t.Fatalf("quien lee los dos: %s", got)
	}
	if got := ask(f.token(t, f.beto, f.beto, authz.ProjectRead)); strings.Contains(got, "cerrado") || !strings.Contains(got, `"example.com/lib"`) {
		t.Fatalf("quien no lee el privado: %s", got)
	}
}
