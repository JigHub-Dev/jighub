package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// due_on se pone al abrir o con PATCH (con project.land), se quita con "", sale en el issue y se busca.
func TestIssueFechaLimiteAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	noLand := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)

	if code, obj, _ := f.send("POST", base, maint, `{"title":"uno","due_on":"2000-01-02"}`); code != 201 || obj["due_on"] != "2000-01-02" || obj["overdue"] != true {
		t.Fatalf("crear con fecha: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, maint, `{"title":"dos"}`); code != 201 || obj["due_on"] != nil {
		t.Fatalf("crear sin fecha: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base, noLand, `{"title":"tres","due_on":"2099-01-02"}`); code != 403 {
		t.Fatalf("abrir con fecha pide project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/2", noLand, `{"due_on":"2099-01-02"}`); code != 403 {
		t.Fatalf("cambiarla pide project.land: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/2", maint, `{"due_on":"pronto","title":"no cambia"}`); code != 422 {
		t.Fatalf("fecha mala: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", base+"/2", maint, `{"due_on":"2099-01-02"}`); code != 200 || obj["due_on"] != "2099-01-02" || obj["title"] != "dos" || obj["overdue"] != nil {
		t.Fatalf("ponerla: %d %v", code, obj)
	}
	for busca, n := range map[string]float64{"is%3Avencido": 1, "vence%3A%3E2050-01-01": 2} {
		code, _, found := f.send("GET", base+"?q="+busca, maint, "")
		if code != 200 || len(found) != 1 || found[0].(map[string]any)["number"] != n {
			t.Errorf("%s: %d %v", busca, code, found)
		}
	}
	if code, obj, _ := f.send("PATCH", base+"/2", maint, `{"due_on":""}`); code != 200 || obj["due_on"] != nil {
		t.Fatalf("quitarla: %d %v", code, obj)
	}
}
