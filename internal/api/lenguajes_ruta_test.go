package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestLenguajesDeUnProyectoAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"main.go": "package main\n", "web/a.ts": "let a = 1\n", "web/README.md": "# web\n", "vendor/x.go": "package x\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	const base = "/api/v1/projects/acme/abierto/languages"
	names := func(query string) (out []string) {
		code, obj, _ := f.send("GET", base+query, token, "")
		if code != 200 {
			t.Fatalf("%q: %d %v", query, code, obj)
		}
		for _, x := range obj["languages"].([]any) {
			out = append(out, x.(map[string]any)["name"].(string))
		}
		return out
	}
	if got := names(""); len(got) != 2 || got[0] != "Go" || got[1] != "TypeScript" {
		t.Fatalf("raíz: %v", got)
	}
	if got := names("?path=web"); len(got) != 1 || got[0] != "TypeScript" {
		t.Fatalf("carpeta: %v", got)
	}
	if code, obj, _ := f.send("GET", base+"?path=no-existe", token, ""); code != 404 {
		t.Fatalf("sin carpeta: %d %v", code, obj)
	}
}
