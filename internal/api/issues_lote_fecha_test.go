package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// En bloque también se pone la fecha límite, y una que no se entiende no cambia nada.
func TestIssueLoteFechaAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	for _, n := range []string{"uno", "dos"} {
		if code, obj, _ := f.send("POST", base, maint, `{"title":"`+n+`"}`); code != 201 {
			t.Fatalf("%s: %d %v", n, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", base+"/bulk", maint, `{"numbers":[1,2],"action":"due_on","value":"pronto"}`); code != 422 {
		t.Fatalf("fecha mala: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/bulk", maint, `{"numbers":[1,2],"action":"due_on","value":"2099-01-02"}`); code != 200 || len(obj["done"].([]any)) != 2 {
		t.Fatalf("en bloque: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", base+"/2", maint, ""); code != 200 || obj["due_on"] != "2099-01-02" {
		t.Fatalf("quedó: %d %v", code, obj)
	}
}
