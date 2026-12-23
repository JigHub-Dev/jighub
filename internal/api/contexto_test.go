package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

func TestPaqueteDeContextoAPI(t *testing.T) {
	f := setup(t)
	code := "package pago\n\n// CobrarPedido cobra.\nfunc CobrarPedido(total int) error {\n\tkey := \"AKIA" + "Q3EGRZXN7WFPLMTK\"\n\t_ = key\n\treturn nil\n}\n"
	files := map[string]string{"go.mod": "module x\n", "AGENTS.md": "a", "CODEOWNERS": "pago/ @ana\n",
		"pago/cobro.go": code, "pago/cobro_test.go": "package pago\n", "doc/leeme.md": "a"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea el cobro", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	url := "/api/v1/projects/acme/abierto/context?q=CobrarPedido+falla"
	status, obj, _ := f.send("GET", url, tok, "")
	if status != 200 {
		t.Fatalf("%d %v", status, obj)
	}
	first := obj["files"].([]any)[0].(map[string]any)
	if first["path"] != "pago/cobro.go" || first["last_change"].(map[string]any)["motive"] != "crea el cobro" {
		t.Errorf("primero: %v", first)
	}
	body, _ := json.Marshal(obj)
	if strings.Contains(string(body), "Q3EGRZXN7") {
		t.Errorf("la clave va tapada: %s", body)
	}
	for _, want := range []string{`"pago/cobro_test.go"`, `"AGENTS.md"`, `"ana"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("falta %s: %s", want, body)
		}
	}
	status, obj, _ = f.send("GET", url+"&max_bytes=2000", tok, "")
	if body, _ := json.Marshal(obj); status != 200 || len(body) > 2100 {
		t.Errorf("se recorta a lo pedido: %d %d", status, len(body))
	}
	for _, bad := range []string{"", "?q=x&max_bytes=10", "?path=../x"} {
		if status, _, _ := f.send("GET", "/api/v1/projects/acme/abierto/context"+bad, tok, ""); status != 400 {
			t.Errorf("%q: %d", bad, status)
		}
	}
	if status, _, _ := f.send("GET", "/api/v1/projects/acme/cerrado/context?q=a", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); status != 404 {
		t.Errorf("un privado ajeno no existe: %d", status)
	}
}

func TestContextoDeUnIssue(t *testing.T) {
	f := setup(t)
	c := conv.New(f.pool, f.q)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, c, labels.New(f.q, c)), Conv: c, Labels: labels.New(f.q, c)})
	files := map[string]string{"pago/cobro.go": "package pago\n\nfunc CobrarPedido() {}\n", "doc/leeme.md": "a"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea el cobro", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	base := "/api/v1/projects/acme/abierto"
	if status, obj, _ := f.send("POST", base+"/issues", tok, `{"title":"Falla el cobro","body":"CobrarPedido no responde"}`); status != 201 {
		t.Fatalf("issue: %d %v", status, obj)
	}
	status, obj, _ := f.send("GET", base+"/context?issue=1", tok, "")
	if status != 200 || obj["files"].([]any)[0].(map[string]any)["path"] != "pago/cobro.go" {
		t.Fatalf("%d %v", status, obj)
	}
	if status, _, _ := f.send("GET", base+"/context?issue=99", tok, ""); status != 404 {
		t.Errorf("un issue que no existe: %d", status)
	}
	if status, _, _ := f.send("GET", base+"/context?issue=x", tok, ""); status != 400 {
		t.Errorf("issue que no es un número: %d", status)
	}
}
