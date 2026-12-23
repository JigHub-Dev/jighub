package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tokens"
)

// GET /api/v1/search/definition: del nombre que un archivo importa a su definición en otro proyecto. Una biblioteca privada
// ajena no sale ni cuenta, el token acotado no alcanza más que lo suyo y el mismo nombre sin importación no vale.
func TestDefinicionEnOtroProyectoAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	files := map[string]string{
		"lib/go.mod":     "module example.com/lib\n",
		"lib/util/u.go":  "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":     "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":    "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
		"suelto/otro.go": "package otro\n\nfunc Agujero() {}\n",
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	vecino, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "vecino", Name: "Vecino", JigdProject: "vecino", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	load := func(p store.Project, paths ...string) {
		t.Helper()
		var touches []map[string]any
		for _, path := range paths {
			touches = append(touches, map[string]any{"path": path, "op": "add", "size": len(files[path])})
		}
		raw, _ := json.Marshal(touches)
		if err := f.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := f.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: 1}); err != nil {
			t.Fatal(err)
		}
		svc := &symbols.Service{Q: f.q}
		for _, path := range paths {
			if symbols.LangOf(path) != "" {
				if err := svc.IndexContent(ctx, p, path, 1, []byte(files[path])); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// La biblioteca es privada y quien la usa, público.
	load(f.priv, "lib/go.mod", "lib/util/u.go")
	load(f.pub, "app/go.mod", "app/main.go")
	load(vecino, "suelto/otro.go")

	def := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/definition?project=acme/abierto&path=app/main.go&name=Agujero&"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}

	if code, _, _ := def("", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, obj := def(ana, "line=5")
	if code != 200 || len(obj["definitions"].([]any)) != 1 || !strings.Contains(raw, `"certainty":"sure"`) || !strings.Contains(raw, `"path":"lib/util/u.go"`) ||
		strings.Contains(raw, "suelto/otro.go") {
		t.Fatalf("con acceso a todo: %d %s", code, raw)
	}
	// En una línea que no tiene que ver con ella no se ofrece.
	if code, raw, obj = def(ana, "line=1"); code != 200 || len(obj["definitions"].([]any)) != 0 {
		t.Fatalf("otra línea: %d %s", code, raw)
	}
	// Sin acceso a la biblioteca: ni el nombre, ni las cifras, ni «quedan más».
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = def(beto, "")
	if code != 200 || len(obj["definitions"].([]any)) != 0 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") ||
		obj["next"] != nil || len(obj["unsearched"].([]any)) != 0 {
		t.Fatalf("sin acceso al privado: %d %s", code, raw)
	}
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{f.pub.ID, vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = def(only, ""); code != 200 || len(obj["definitions"].([]any)) != 0 || strings.Contains(raw, "cerrado") {
		t.Fatalf("token acotado: %d %s", code, raw)
	}
	// Sin alcanzar el proyecto del archivo, no existe.
	other, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "otro", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, _ = def(other, ""); code != 404 {
		t.Fatalf("token sin el proyecto del archivo: %d %s", code, raw)
	}
}
