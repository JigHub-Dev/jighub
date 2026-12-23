package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// «yo» y «me» asignan a quien llama, como en las búsquedas (asignado:yo): al abrir, al editar y en lote. Y «is:blocked»
// busca lo bloqueado en vez de la palabra.
func TestAsignarseConYoYBuscarLoBloqueado(t *testing.T) {
	f := setup(t)
	f.withIssues()
	src := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	suyos := func(n string) []any {
		t.Helper()
		code, obj, _ := f.send("GET", src+"/issues/"+n, tok, "")
		if code != 200 {
			t.Fatalf("ver #%s: %d %v", n, code, obj)
		}
		list, _ := obj["assignees"].([]any)
		return list
	}
	if code, obj, _ := f.send("POST", src+"/issues", tok, `{"title":"uno","assignees":["yo"]}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", src+"/issues", tok, `{"title":"dos"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", src+"/issues/2", tok, `{"add_assignees":["@me"],"add_blocked_by":[1]}`); code != 200 {
		t.Fatalf("editar: %d %v", code, obj)
	}
	for _, n := range []string{"1", "2"} {
		if len(suyos(n)) != 1 {
			t.Fatalf("#%s quedó sin responsable: %v", n, suyos(n))
		}
	}
	if code, obj, _ := f.send("POST", src+"/issues/bulk", tok, `{"numbers":[1,2],"action":"unassign","value":"yo"}`); code != 200 {
		t.Fatalf("lote: %d %v", code, obj)
	}
	if len(suyos("1"))+len(suyos("2")) != 0 {
		t.Fatal("el lote no desasignó a quien llamaba")
	}
	code, obj, _ := f.send("GET", src+"/issues?q=is%3Ablocked", tok, "")
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 1 || data[0].(map[string]any)["number"] != float64(2) {
		t.Fatalf("is:blocked: %d %v", code, obj)
	}
}
