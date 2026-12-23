package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestDocumentacionQueQuedoAtras(t *testing.T) {
	f := setup(t)
	f.withWiki()
	v := func(files map[string]string) fakejigd.Version {
		return fakejigd.Version{Agent: "ana", Motive: "m", Task: "t", Files: files}
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{
		v(map[string]string{"a.go": "1", "b.go": "1", "docs/guia.md": "usa `../a.go` y `b.go`"}),
		v(map[string]string{"a.go": "2", "b.go": "1", "docs/guia.md": "usa `../a.go` y `b.go`"}),
	}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Operar","body":"Ver b.go y a.go."}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	url := "/api/v1/projects/acme/abierto/stale-docs"
	stale := func(query string) []any {
		code, obj, _ := f.send("GET", url+query, ana, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", query, code, obj)
		}
		return obj["stale"].([]any)
	}
	// La página se escribe ahora y los cambios del juguete son posteriores solo si se la envejece.
	f.exec(t, "UPDATE wiki_pages SET updated_at = '2000-01-01'")
	got := stale("")
	if len(got) != 2 {
		t.Fatalf("la página y la guía: %v", got)
	}
	for _, d := range got {
		doc := d.(map[string]any)
		changed := doc["changed"].([]any)
		first := changed[0].(map[string]any)
		if first["path"] != "a.go" || first["tx"].(float64) != 2 {
			t.Errorf("%v", doc)
		}
		if doc["kind"] == "file" && (doc["path"] != "docs/guia.md" || len(changed) != 1) {
			t.Errorf("la guía solo debe a.go: %v", doc)
		}
	}
	if got := stale("?since=@2"); len(got) != 0 {
		t.Errorf("nada cambió después de @2: %v", got)
	}
	f.exec(t, "UPDATE wiki_pages SET updated_at = '2100-01-01'")
	if got := stale(""); len(got) != 1 {
		t.Errorf("queda la guía: %v", got)
	}
	if code, _, _ := f.send("GET", url+"?since=x", ana, ""); code != 400 {
		t.Errorf("since que no es un @N: %d", code)
	}
}
