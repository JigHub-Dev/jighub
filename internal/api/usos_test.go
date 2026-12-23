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

// GET /api/v1/search/uses: lo privado ajeno no sale ni cuenta, el token acotado no alcanza más que lo suyo y el mismo nombre
// sin importación no es un uso.
func TestUsosDeSimboloAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	files := map[string]string{
		"lib/go.mod":     "module example.com/lib\n",
		"lib/util/u.go":  "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":     "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":    "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
		"suelto/otro.go": "package otro\n\nfunc Agujero() {}\n\nfunc f() { Agujero() }\n",
	}
	// El jigd de juguete sirve todos los archivos a cualquiera: qué tiene cada proyecto lo dice su índice de rutas.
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
	load(f.pub, "lib/go.mod", "lib/util/u.go")
	load(f.priv, "app/go.mod", "app/main.go")
	load(vecino, "suelto/otro.go")

	uses := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/uses?project=acme/abierto&name=Agujero&"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}

	if code, _, _ := uses("", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, obj := uses(ana, "path=lib/util/u.go")
	if code != 200 || obj["searched"].(float64) != 2 || !strings.Contains(raw, `"certainty":"sure"`) || !strings.Contains(raw, `"app/main.go"`) ||
		strings.Contains(raw, "suelto/otro.go") {
		t.Fatalf("con acceso a todo: %d %s", code, raw)
	}
	// Sin acceso al privado: ni el nombre, ni las cifras, ni «quedan más».
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = uses(beto, "")
	if code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") || strings.Contains(raw, "app/main.go") ||
		obj["next"] != nil || len(obj["unsearched"].([]any)) != 0 {
		t.Fatalf("sin acceso al privado: %d %s", code, raw)
	}
	// Pedirlo por su nombre responde como lo que no existe.
	if code, raw, obj = uses(beto, "in=acme/cerrado"); code != 200 || obj["searched"].(float64) != 0 || strings.Contains(raw, "cerrado") {
		t.Fatalf("in= ajeno: %d %s", code, raw)
	}
	// Un token acotado a dos proyectos no alcanza el privado aunque su dueña sí.
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{f.pub.ID, vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = uses(only, ""); code != 200 || obj["searched"].(float64) != 1 || strings.Contains(raw, "cerrado") {
		t.Fatalf("token acotado: %d %s", code, raw)
	}
	// Y sin alcanzar el proyecto del símbolo, no existe.
	other, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "otro", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, _ = uses(other, "path=lib/util/u.go"); code != 404 {
		t.Fatalf("token sin el proyecto del símbolo: %d %s", code, raw)
	}
}
