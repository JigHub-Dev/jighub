package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Un PATCH con una relación que no entra responde error sin haber cambiado el título ni las demás relaciones.
func TestPatchConRelacionMalaNoCambiaNada(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	for _, n := range []string{"uno", "dos"} {
		if code, obj, _ := f.send("POST", base, maint, `{"title":"`+n+`"}`); code != 201 {
			t.Fatalf("%s: %d %v", n, code, obj)
		}
	}
	for _, rel := range []string{
		`"sub_issues_order":[99]`,
		`"sub_issues":[2],"sub_issues_order":[2,2]`,
		`"remove_blocked_by":[99]`,
		`"remove_blocked_by":[1]`,
		`"parent":2,"sub_issues":[2]`,
	} {
		if code, obj, _ := f.send("PATCH", base+"/1", maint, `{"title":"otro",`+rel+`}`); code != 422 && code != 409 {
			t.Errorf("%s: %d %v", rel, code, obj)
		}
		_, obj, _ := f.send("GET", base+"/1", maint, "")
		if obj["title"] != "uno" || obj["parent"] != nil {
			t.Fatalf("%s cambió algo: %v", rel, obj)
		}
	}
	// Lo que sí entra sigue entrando de una vez.
	if code, obj, _ := f.send("PATCH", base+"/1", maint, `{"title":"otro","sub_issues":[2],"sub_issues_order":[2],"remove_blocked_by":[2]}`); code != 200 || obj["title"] != "otro" {
		t.Fatalf("petición buena: %d %v", code, obj)
	}
}
