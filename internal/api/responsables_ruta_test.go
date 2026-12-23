package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestResponsablesDeUnaRutaAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"CODEOWNERS": "* @nadie\ndocs/ @ana @ANA @acme/web\n", "docs/a.md": "hola\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	const base = "/api/v1/projects/acme/abierto/path-owners"

	code, obj, _ := f.send("GET", base+"?path=docs/nuevo.md", token, "")
	if code != 200 {
		t.Fatalf("%d %v", code, obj)
	}
	owners := obj["owners"].([]any)
	if len(owners) != 2 || owners[0].(map[string]any)["user"] != f.ana.Handle || owners[1].(map[string]any)["team"] != true {
		t.Fatalf("responsables: %v", owners)
	}
	if obj["pattern"] != "docs/" || obj["line"] != float64(2) || obj["has_codeowners"] != true {
		t.Fatalf("regla: %v", obj)
	}
	if code, obj, _ = f.send("GET", base, token, ""); code != 400 {
		t.Fatalf("sin path: %d %v", code, obj)
	}
	other := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, obj, _ = f.send("GET", "/api/v1/projects/acme/secreto/path-owners?path=a", other, ""); code != 404 {
		t.Fatalf("privado ajeno: %d %v", code, obj)
	}
}
