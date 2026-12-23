package web_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/store"
	"jighub/internal/symbols"

	"jighub/internal/codesearch/fakejigd"
)

// `/buscar/definicion`: la definición en otro proyecto de un nombre importado. Una copia privada de una organización ajena no
// sale ni vuelve dudoso lo que sí se ve.
func TestDefinicionEnOtroProyectoWeb(t *testing.T) {
	files := map[string]string{
		"lib/go.mod":    "module example.com/lib\n",
		"lib/util/u.go": "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":    "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":   "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
	}
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	crea := func(p store.CreateProjectParams, paths ...string) {
		t.Helper()
		proj, err := e.q.CreateProject(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		var touches []map[string]any
		for _, path := range paths {
			touches = append(touches, map[string]any{"path": path, "op": "add", "size": len(files[path])})
		}
		raw, _ := json.Marshal(touches)
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: proj.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: proj.ID, Tx: 1, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: proj.ID, TouchTip: 1}); err != nil {
			t.Fatal(err)
		}
		svc := &symbols.Service{Q: e.q}
		for _, path := range paths {
			if symbols.LangOf(path) != "" {
				if err := svc.IndexContent(ctx, proj, path, 1, []byte(files[path])); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	crea(store.CreateProjectParams{OrgID: equipo.ID, Slug: "lib", Name: "Lib", JigdProject: "lib", Visibility: "private"}, "lib/go.mod", "lib/util/u.go")
	crea(store.CreateProjectParams{OrgID: equipo.ID, Slug: "app", Name: "App", JigdProject: "app", Visibility: "private"}, "app/go.mod", "app/main.go")
	crea(store.CreateProjectParams{OrgID: ajena.ID, Slug: "zzcopia", Name: "Zzcopia", JigdProject: "zzcopia", Visibility: "private"}, "lib/go.mod", "lib/util/u.go")

	const q = "/buscar/definicion?proyecto=equipo/app&nombre=Agujero&ruta=app/main.go&linea=5"
	b := expect(t, e.get(t, q), 200, "equipo/lib", "lib/util/u.go", "seguro", "example.com/lib/util", "/buscar/usos?")
	notContain(t, "privado ajeno", b, "zzcopia", "zzajena")
	expect(t, e.get(t, q+"&parcial=1"), 200, "En otros proyectos", "equipo/lib")
	expect(t, e.get(t, "/buscar/definicion?proyecto=zzajena/zzcopia&nombre=Agujero&ruta=lib/util/u.go"), 404)
}
