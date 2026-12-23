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

// El mapa: el proyecto privado usa al público; solo lo ve quien lee los dos, y de lo que no se lee no sale ni el nombre.
func TestMapaDeDependenciasAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// El juguete sirve los mismos archivos a todos; cada proyecto tiene indexadas sus propias rutas.
	files := map[string]string{
		"go.mod":      "module example.com/lib\n\nrequire example.com/dep v1.0.0\n",
		"app/go.mod":  "module example.com/app\n\nrequire (\n\texample.com/lib v1.2.0\n\texample.com/dep v1.1.0\n)\n",
		"app/main.go": "package main\n\nimport _ \"example.com/lib/x\"\n",
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for _, indexed := range []struct {
		p     store.Project
		paths []string
	}{{f.pub, []string{"go.mod"}}, {f.priv, []string{"app/go.mod", "app/main.go"}}} {
		p := indexed.p
		var touches []map[string]any
		for _, path := range indexed.paths {
			touches = append(touches, map[string]any{"path": path, "op": "add", "size": len(files[path])})
		}
		raw, _ := json.Marshal(touches)
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: raw}); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/orgs/acme/dependency-map"
	member := f.token(t, f.ana, f.ana, authz.ProjectRead)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	ask := func(query, token string) string {
		t.Helper()
		code, obj, _ := f.send("GET", path+query, token, "")
		if code != 200 {
			t.Fatalf("%d %v", code, obj)
		}
		b, _ := json.Marshal(obj)
		return string(b)
	}
	if code, _, _ := f.send("GET", path, "", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	all := ask("", member)
	for _, want := range []string{`"project":"acme/cerrado"`, `"uses":"acme/abierto"`, `"example.com/lib"`, `"app/main.go"`, `"example.com/dep"`, `"v1.1.0"`} {
		if !strings.Contains(all, want) {
			t.Errorf("falta %s en %s", want, all)
		}
	}
	if got := ask("?from=abierto", member); !strings.Contains(got, `"level":1,"projects":["acme/cerrado"]`) {
		t.Errorf("orden desde abierto: %s", got)
	}
	if got := ask("", outsider); strings.Contains(got, "cerrado") || strings.Contains(got, "example.com/app") {
		t.Errorf("quien no lee el privado: %s", got)
	}
	for _, from := range []string{"cerrado", "no-existe"} {
		if code, obj, _ := f.send("GET", path+"?from="+from, outsider, ""); code != 400 || errCode(obj) != "invalid_request" {
			t.Errorf("from=%s: %d %v", from, code, obj)
		}
	}
}
