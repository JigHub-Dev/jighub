package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Un issue nace ya como sub-issue y con sus dependencias; un número equivocado no deja nada abierto.
func TestIssueAbrirConRelacionesAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)

	for _, n := range []string{"padre", "previo"} {
		if code, obj, _ := f.send("POST", base, maint, `{"title":"`+n+`"}`); code != 201 {
			t.Fatalf("%s: %d %v", n, code, obj)
		}
	}
	code, obj, _ := f.send("POST", base, maint, `{"title":"hijo","parent":1,"blocked_by":[2]}`)
	if code != 201 || obj["parent"] != float64(1) || len(obj["blocked_by"].([]any)) != 1 || obj["warnings"] != nil {
		t.Fatalf("con relaciones: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, maint, `{"title":"mal","parent":99}`); code != 422 {
		t.Fatalf("padre que no existe: %d %v", code, obj)
	}
	if code, _, found := f.send("GET", base, maint, ""); code != 200 || len(found) != 3 {
		t.Fatalf("el fallo no debía abrir nada: %d %v", code, found)
	}
	if code, obj, _ := f.send("POST", base, noLand, `{"title":"x","parent":1}`); code != 403 {
		t.Fatalf("relacionar pide project.land: %d %v", code, obj)
	}
}
