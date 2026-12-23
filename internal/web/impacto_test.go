package web_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

// /buscar/afectados: quién usa fuera lo que un @N quita. La copia en una organización ajena no sale.
func TestAfectadosFueraWeb(t *testing.T) {
	uno := map[string]string{
		"lib/go.mod":    "module example.com/lib\n",
		"lib/util/u.go": "package util\n\nfunc Agujero() {}\n",
		"app/go.mod":    "module example.com/app\n\nrequire example.com/lib v1.0.0\n",
		"app/main.go":   "package main\n\nimport \"example.com/lib/util\"\n\nfunc main() { util.Agujero() }\n",
	}
	dos := maps.Clone(uno)
	dos["lib/util/u.go"] = "package util\n"
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{
		{Agent: "ana", Motive: "crea", Task: "t1", Files: uno}, {Agent: "ana", Motive: "quita", Task: "t2", Files: dos}}})
	ctx := context.Background()
	equipo, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "zzajena", Name: "Zzajena"})
	if err != nil {
		t.Fatal(err)
	}
	touch := func(p store.Project, tx int64, op string, files map[string]string, paths ...string) {
		t.Helper()
		var touches []map[string]any
		for _, path := range paths {
			touches = append(touches, map[string]any{"path": path, "op": op, "size": len(files[path])})
		}
		raw, _ := json.Marshal(touches)
		if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: tx}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: tx, Touches: raw}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: tx}); err != nil {
			t.Fatal(err)
		}
		svc := &symbols.Service{Q: e.q}
		for _, path := range paths {
			if symbols.LangOf(path) != "" {
				if err := svc.IndexContent(ctx, p, path, uint64(tx), []byte(files[path])); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	crea := func(p store.CreateProjectParams) store.Project {
		t.Helper()
		proj, err := e.q.CreateProject(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return proj
	}
	lib := crea(store.CreateProjectParams{OrgID: equipo.ID, Slug: "lib", Name: "Lib", JigdProject: "lib", Visibility: "private"})
	touch(lib, 1, "add", uno, "lib/go.mod", "lib/util/u.go")
	touch(lib, 2, "modify", dos, "lib/util/u.go")
	touch(crea(store.CreateProjectParams{OrgID: equipo.ID, Slug: "app", Name: "App", JigdProject: "app", Visibility: "private"}), 1, "add", uno, "app/go.mod", "app/main.go")
	touch(crea(store.CreateProjectParams{OrgID: ajena.ID, Slug: "zzuso", Name: "Zzuso", JigdProject: "zzuso", Visibility: "private"}), 1, "add", uno, "app/go.mod", "app/main.go")

	b := expect(t, e.get(t, "/buscar/afectados?proyecto=equipo/lib&cambio=2"), 200, "Agujero", "quitada", "equipo/app", "app/main.go", "seguro")
	notContain(t, "privado ajeno", b, "zzuso", "zzajena")
	expect(t, e.get(t, "/buscar/afectados?proyecto=zzajena/zzuso&cambio=1"), 404)
	expect(t, e.get(t, "/buscar/afectados?proyecto=equipo/lib"), 404)

	// La variante por propuesta, dentro de su página: al abrirla no busca nada; el botón trae solo el trozo.
	e.srv.Proposals().SetTrunkSyncInline(true)
	w := e.postForm(t, "/equipo/lib/propuestas", url.Values{"titulo": {"Pide n"}, "modo": {"archivo"}, "base": {"1"},
		"ruta": {"lib/util/u.go"}, "contenido": {"package util\n\nfunc Agujero(n int) {}\n"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("proponer: %d %s", w.Code, w.Body.String())
	}
	b = expect(t, e.get(t, "/equipo/lib/propuestas/1"), 200, "Afectados fuera", "parte=panel")
	notContain(t, "sin pulsar", b, "app/main.go")
	const search = "/buscar/afectados?proyecto=equipo/lib&propuesta=1"
	panel := expect(t, e.getHX(t, search+"&parte=panel"), 200, "Agujero", "cambia de firma", "equipo/app", "seguro", "versión 1")
	notContain(t, "el trozo", panel, "<html", "zzuso", "zzajena")
	page := expect(t, e.get(t, search), 200, "<html", "cambia de firma", "app/main.go")
	notContain(t, "la página entera", page, "zzuso", "zzajena")
}
