package api_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Los criterios se leen como lista y se marcan uno a uno sin sacar el issue de la cola; quien no puede editar el texto, no marca.
func TestIssueCriteriaAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	src := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", src+"/issues", maint, `{"title":"Con criterios","body":"- [ ] compila\n- [ ] hay prueba\n"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", src+"/issues/1/queue", maint, `{}`); code != 204 {
		t.Fatalf("encolar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", src+"/issues/1/tasks", maint, "")
	if code != 200 || obj["total"].(float64) != 2 || obj["done"].(float64) != 0 {
		t.Fatalf("lista: %d %v", code, obj)
	}
	version := obj["text_version"].(string)
	if code, obj, _ := f.send("PATCH", src+"/issues/1/tasks/1", noLand, `{"checked":true,"title":"compila"}`); code != 403 {
		t.Fatalf("ni autor ni project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", src+"/issues/1/tasks/1", maint, `{"checked":true}`); code != 422 {
		t.Fatalf("sin decir qué casilla se leyó: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", src+"/issues/1/tasks/1", maint, `{"checked":true,"title":"otra cosa"}`); code != 409 || errCode(obj) != "text_changed" {
		t.Fatalf("la casilla ya es otra: %d %v", code, obj)
	}
	for range 2 { // repetirlo no la desmarca
		code, obj, _ = f.send("PATCH", src+"/issues/1/tasks/1", maint, `{"checked":true,"title":"compila"}`)
		if code != 200 || obj["done"].(float64) != 1 {
			t.Fatalf("marcar: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PATCH", src+"/issues/1/tasks/2", maint, `{"checked":true,"text_version":"`+version+`"}`); code != 409 {
		t.Fatalf("la marca vieja: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", src+"/queue/next", maint, `{"agent":"claude-1"}`)
	if code != 200 || obj["number"].(float64) != 1 || !strings.Contains(obj["brief"].(string), "issue marcar") {
		t.Fatalf("sigue en la cola tras marcar: %d %v", code, obj)
	}
	// Cerrar como resuelto con un criterio sin marcar se hace, y avisa.
	code, obj, _ = f.send("PATCH", src+"/issues/1", maint, `{"state":"closed"}`)
	if warnings, _ := obj["warnings"].([]any); code != 200 || !slices.Contains(warnings, any("queda 1 casilla sin marcar en la descripción")) {
		t.Fatalf("cerrar con pendientes: %d %v", code, obj)
	}
}
