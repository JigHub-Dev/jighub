package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestFichaDeProyectoAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"go.mod": "module x\n", "AGENTS.md": "a", "CODEOWNERS": "docs/ @ana\n", "cmd/x/main.go": "package main\n"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/card", f.token(t, f.ana, f.ana, authz.ProjectRead), "")
	if code != 200 || obj["files"] != float64(4) || obj["tx"] != float64(1) {
		t.Fatalf("%d %v", code, obj)
	}
	if guides := obj["guides"].([]any); len(guides) != 2 || guides[0] != "AGENTS.md" {
		t.Errorf("guías: %v", guides)
	}
	if len(obj["commands"].([]any)) != 2 || len(obj["owner_rules"].([]any)) != 1 {
		t.Errorf("órdenes y responsables: %v", obj)
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/card", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("un privado ajeno no existe: %d", code)
	}
}
