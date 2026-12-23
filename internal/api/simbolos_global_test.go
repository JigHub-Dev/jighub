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

// GET /api/v1/search/symbols: un nombre en todos los proyectos. El privado ajeno no sale ni cuenta, el público en el que no se
// está sí se mira (salvo en cuarentena), y el token acotado no alcanza más que lo suyo.
func TestBuscarSimbolosEnTodosLosProyectos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	files := map[string]string{
		"util/u.go":  "package util\n\nfunc Agujero() {}\n\nfunc AgujeroNegro() {}\n",
		"app/x.go":   "package app\n\nfunc TapaAgujero() {}\n",
		"suelto.go":  "package otro\n\nfunc Agujero() {}\n",
		"nada/n.txt": "nada\n",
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
	load(f.priv, "util/u.go")
	load(f.pub, "app/x.go")
	load(vecino, "suelto.go")

	search := func(token, query string) (int, string, map[string]any) {
		code, obj, _ := f.send("GET", "/api/v1/search/symbols?"+query, token, "")
		raw, _ := json.Marshal(obj)
		return code, string(raw), obj
	}

	if code, _, _ := search("", "q=Agujero"); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	code, raw, obj := search(ana, "q=Agujero")
	list, _ := obj["symbols"].([]any)
	if code != 200 || len(list) != 4 || list[0].(map[string]any)["name"] != "Agujero" || list[3].(map[string]any)["name"] != "TapaAgujero" {
		t.Fatalf("con acceso a todo: %d %s", code, raw)
	}
	if code, raw, obj = search(ana, "q=Agujero&match=prefix"); code != 200 || len(obj["symbols"].([]any)) != 3 || strings.Contains(raw, "TapaAgujero") {
		t.Fatalf("por prefijo: %d %s", code, raw)
	}
	if code, raw, _ = search(ana, "q=A"); code != 400 {
		t.Fatalf("una letra: %d %s", code, raw)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	code, raw, obj = search(beto, "q=Agujero")
	if code != 200 || len(obj["symbols"].([]any)) != 2 || strings.Contains(raw, "cerrado") {
		t.Fatalf("sin estar en ninguno: %d %s", code, raw)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET quarantined_at = now() WHERE id = $1`, vecino.ID); err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = search(beto, "q=Agujero"); code != 200 || len(obj["symbols"].([]any)) != 1 || strings.Contains(raw, "suelto.go") {
		t.Fatalf("en cuarentena: %d %s", code, raw)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE projects SET quarantined_at = NULL WHERE id = $1`, vecino.ID); err != nil {
		t.Fatal(err)
	}
	only, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: []authz.Action{authz.ProjectRead},
		ProjectIDs: []uuid.UUID{vecino.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, raw, obj = search(only, "q=Agujero"); code != 200 || len(obj["symbols"].([]any)) != 1 || strings.Contains(raw, "cerrado") {
		t.Fatalf("token acotado: %d %s", code, raw)
	}
}
