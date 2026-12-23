package web_test

import (
	"context"
	"encoding/json"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// `/buscar/simbolos`: un nombre en todos los proyectos en los que se está. La copia de una organización ajena no sale.
func TestBuscarDefinicionesEnTodosLosProyectosWeb(t *testing.T) {
	files := map[string]string{"util/u.go": "package util\n\nfunc Agujero() {}\n"}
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
	crea := func(p store.CreateProjectParams) {
		t.Helper()
		proj, err := e.q.CreateProject(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal([]map[string]any{{"path": "util/u.go", "op": "add", "size": len(files["util/u.go"])}})
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: proj.ID, IndexedTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: proj.ID, Tx: 1, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: proj.ID, TouchTip: 1}); err != nil {
			t.Fatal(err)
		}
		if err := (&symbols.Service{Q: e.q}).IndexContent(ctx, proj, "util/u.go", 1, []byte(files["util/u.go"])); err != nil {
			t.Fatal(err)
		}
	}
	crea(store.CreateProjectParams{OrgID: equipo.ID, Slug: "lib", Name: "Lib", JigdProject: "lib", Visibility: "private"})
	crea(store.CreateProjectParams{OrgID: ajena.ID, Slug: "zzcopia", Name: "Zzcopia", JigdProject: "zzcopia", Visibility: "private"})

	b := expect(t, e.get(t, "/buscar/simbolos?q=Agujero"), 200, "equipo/lib", "util/u.go", "#L3")
	notContain(t, "privado ajeno", b, "zzcopia", "zzajena")
	expect(t, e.get(t, "/buscar/simbolos"), 200, "Buscar definiciones")
	expect(t, e.get(t, "/buscar/simbolos?q=A"), 200, "Escribe de 2 a 100 letras")
}
