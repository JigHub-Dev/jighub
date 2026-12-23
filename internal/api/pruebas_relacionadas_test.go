package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

func TestPruebasRelacionadasAPI(t *testing.T) {
	f := setup(t)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"go.mod": "module x\n", "pago/pago.go": "package pago\n", "pago/pago_test.go": "package pago\n",
			"api/api_test.go": "package api\n\nimport \"x/pago\"\n", "doc/leeme.md": "a"}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	url := "/api/v1/projects/acme/abierto/related-tests?path=pago"
	code, obj, _ := f.send("GET", url, tok, "")
	if code != 200 {
		t.Fatalf("%d %v", code, obj)
	}
	tests := obj["tests"].([]any)
	if len(tests) != 2 || tests[0].(map[string]any)["path"] != "pago/pago_test.go" || tests[1].(map[string]any)["why"] != "importa" {
		t.Errorf("pruebas: %v", tests)
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/abierto/related-tests", tok, ""); code != 400 {
		t.Errorf("sin path: %d", code)
	}
	if code, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/related-tests?path=a.go", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("un privado ajeno no existe: %d", code)
	}
}
