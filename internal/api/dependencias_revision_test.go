package api_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// GET …/dependencies/review?change=: los paquetes los ve quien lee; los fallos, quien puede entrar cambios.
func TestRevisionDeDependenciasAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	uno := map[string]string{"go.mod": "module example.com/app\n\nrequire example.com/x v1.0.0\n"}
	dos := map[string]string{"go.mod": "module example.com/app\n\nrequire example.com/x v1.1.0\n"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: uno}, {Agent: "ana", Motive: "sube x", Task: "t2", Files: dos}}})
	f.a.SetTools(api.Tools{JD: fj.Client, Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for i, files := range []map[string]string{uno, dos} {
		tx := int64(i + 1)
		op := "add"
		if i > 0 {
			op = "modify"
		}
		raw, _ := json.Marshal([]map[string]any{{"path": "go.mod", "op": op, "size": len(files["go.mod"])}})
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: f.pub.ID, IndexedTip: tx}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.pub.ID, Tx: tx, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: f.pub.ID, TouchTip: tx}); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/projects/acme/abierto/dependencies/review"
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	lander := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)

	code, obj, _ := f.send("GET", path+"?change=2", reader, "")
	if code != 200 || obj["faults"] != false {
		t.Fatalf("quien lee: %d %v", code, obj)
	}
	changes, _ := obj["changes"].([]any)
	if len(changes) != 1 {
		t.Fatalf("cambios: %v", obj)
	}
	if x := changes[0].(map[string]any); x["name"] != "example.com/x" {
		t.Fatalf("paquete: %v", x)
	}
	if code, obj, _ = f.send("GET", path+"?change=@2", lander, ""); code != 200 || obj["faults"] != true {
		t.Fatalf("quien entra cambios: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", path+"?change=2&since=1", reader, ""); code != 200 || len(obj["changes"].([]any)) != 1 {
		t.Fatalf("tramo: %d %v", code, obj)
	}
	for q, want := range map[string]int{"?change=2&since=2": 400, "?proposal=1&since=1": 400, "": 400, "?change=2&proposal=1": 400, "?change=x": 400, "?change=99": 404} {
		if code, obj, _ := f.send("GET", path+q, lander, ""); code != want {
			t.Errorf("%q: %d %v", q, code, obj)
		}
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/dependencies/review?change=1", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("proyecto que no se ve: %d", code)
	}
}
