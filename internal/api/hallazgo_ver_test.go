package api_test

import (
	"encoding/json"
	"testing"

	"jighub/internal/authz"
)

const sarifPlain = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"lint"}},
"results":[{"ruleId":"L1","message":{"text":"sobra"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"a/b.go"},"region":{"startLine":3}}}]}]}]}`

// Un resultado dice en qué quedó y su issue: el borrador mientras no hay ninguno y después el que ya lleva su marca.
func TestEnQueQuedoUnResultado(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	f.withIssues()
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectComment)
	if code, obj, _ := f.send("POST", gateBase+"/changes/1/analysis/sarif", tok, sarifPlain); code != 201 {
		t.Fatalf("enviar: %d %v", code, obj)
	}
	_, _, found := f.send("GET", gateBase+"/analysis/findings", tok, "")
	path := gateBase + "/analysis/findings/" + found[0].(map[string]any)["id"].(string)

	code, obj, _ := f.send("GET", path, tok, "")
	issue, _ := obj["issue"].(map[string]any)
	if code != 200 || obj["status"] != "open" || issue["title"] == nil || issue["body"] == nil {
		t.Fatalf("%d %v", code, obj)
	}
	draft, _ := json.Marshal(map[string]any{"title": issue["title"], "body": issue["body"]})
	if code, made, _ := f.send("POST", gateBase+"/issues", tok, string(draft)); code != 201 {
		t.Fatalf("abrir: %d %v", code, made)
	}
	_, obj, _ = f.send("GET", path, tok, "")
	issue = obj["issue"].(map[string]any)
	if len(issue["existing"].([]any)) != 1 || issue["body"] != nil {
		t.Fatalf("no lo reconoce: %v", issue)
	}
	if code, obj, _ = f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 403 {
		t.Fatalf("sin poder entrar cambios: %d %v", code, obj)
	}
}
