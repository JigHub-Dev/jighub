package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// GET /api/v1/issues busca entre los proyectos que quien llama puede leer: el anónimo solo ve el público, un token ve los suyos.
func TestIssuesSearchAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	for _, path := range []string{"/api/v1/projects/acme/abierto/issues", "/api/v1/projects/acme/cerrado/issues"} {
		title := "El login falla"
		if path[len(path)-14:] == "cerrado/issues" {
			title = "Plan secreto"
		}
		if code, obj, _ := f.send("POST", path, maint, `{"title":"`+title+`","assignees":["ana"]}`); code != 201 {
			t.Fatalf("crear en %s: %d %v", path, code, obj)
		}
	}
	titles := func(arr []any) map[string]string {
		out := map[string]string{}
		for _, x := range arr {
			m := x.(map[string]any)
			out[m["title"].(string)] = m["org"].(string) + "/" + m["project"].(string)
		}
		return out
	}

	code, _, arr := f.send("GET", "/api/v1/issues", "", "")
	got := titles(arr)
	if code != 200 || len(got) != 1 || got["El login falla"] != "acme/abierto" {
		t.Fatalf("anónimo: %d %v", code, got)
	}
	code, _, arr = f.send("GET", "/api/v1/issues", maint, "")
	if got = titles(arr); code != 200 || len(got) != 2 || got["Plan secreto"] != "acme/cerrado" {
		t.Fatalf("con acceso a los dos: %d %v", code, got)
	}
	if _, _, arr = f.send("GET", "/api/v1/issues?q=proyecto:cerrado", maint, ""); len(arr) != 1 || titles(arr)["Plan secreto"] == "" {
		t.Fatalf("proyecto:cerrado: %v", arr)
	}
	if _, _, arr = f.send("GET", "/api/v1/issues?q=org:otra", maint, ""); len(arr) != 0 {
		t.Fatalf("org:otra: %v", arr)
	}
	if _, _, arr = f.send("GET", "/api/v1/issues?q=asignado:yo", maint, ""); len(arr) != 2 {
		t.Fatalf("asignado:yo de ana: %v", arr)
	}
	if _, _, arr = f.send("GET", "/api/v1/issues?q=asignado:yo", reader, ""); len(arr) != 0 {
		t.Fatalf("asignado:yo de beto: %v", arr)
	}
	// Un agente con cuenta pide con su token lo que tiene asignado.
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", maint, `{"title":"Para el agente","assignees":["claude-ana"]}`); code != 201 {
		t.Fatalf("asignar al agente: %d %v", code, obj)
	}
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead)
	if _, _, arr = f.send("GET", "/api/v1/issues?q=is:open+asignado:yo", agent, ""); len(arr) != 1 || titles(arr)["Para el agente"] == "" {
		t.Fatalf("asignado:yo de un agente: %v", arr)
	}
	// beto no lee el privado: ni listado ni por búsqueda de texto.
	if _, _, arr = f.send("GET", "/api/v1/issues?q=secreto", reader, ""); len(arr) != 0 {
		t.Fatalf("beto no debe ver el privado: %v", arr)
	}
	if code, obj, _ := f.send("GET", "/api/v1/issues?q=asignado:yo", "", ""); code != 422 || errCode(obj) != "invalid_query" {
		t.Fatalf("yo sin cuenta: %d %v", code, obj)
	}
}
