package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// La historia de un issue: lo que se le hizo, por páginas, y la de un proyecto privado no la ve quien no lo lee.
func TestHistoriaDeUnIssue(t *testing.T) {
	f, _ := conImportador(t)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment)
	const issues = "/api/v1/projects/acme/cerrado/issues"

	if code, obj, _ := f.send("POST", issues, tok, `{"title":"Uno","body":"texto"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	f.send("PATCH", issues+"/1", tok, `{"title":"Uno de verdad"}`)
	f.send("PATCH", issues+"/1", tok, `{"state":"closed"}`)

	code, obj, arr, _ := f.get(issues+"/1/history", tok)
	if code != 200 || len(arr) < 2 {
		t.Fatalf("historia: %d %v", code, obj)
	}
	seen := map[string]map[string]any{}
	for _, v := range arr {
		e := v.(map[string]any)
		seen[e["event"].(string)] = e["data"].(map[string]any)
	}
	if seen["renamed"]["to"] != "Uno de verdad" || seen["closed"] == nil {
		t.Fatalf("eventos: %v", seen)
	}

	code, obj, first, _ := f.get(issues+"/1/history?limit=1", tok)
	next, _ := obj["next_cursor"].(string)
	if code != 200 || len(first) != 1 || next == "" {
		t.Fatalf("primera página: %d %v", code, obj)
	}
	if code, obj, second, _ := f.get(issues+"/1/history?limit=1&cursor="+next, tok); code != 200 || len(second) != 1 ||
		second[0].(map[string]any)["id"] == first[0].(map[string]any)["id"] {
		t.Fatalf("segunda página: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(issues+"/1/history", ""); code != 404 {
		t.Fatalf("sin token en un privado: %d", code)
	}
	if code, _, _, _ := f.get(issues+"/99/history", tok); code != 404 {
		t.Fatalf("un issue que no existe: %d", code)
	}
}
