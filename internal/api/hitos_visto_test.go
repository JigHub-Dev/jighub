package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Dos editan la descripción del mismo hito: con `text_version`, el segundo no pisa al primero.
func TestDescripcionDeHitoNoSePisa(t *testing.T) {
	f := setup(t)
	f.withIssues()
	const base = "/api/v1/projects/acme/abierto/milestones"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)

	code, o, _ := f.send("POST", base, maint, `{"title":"Uno","description":"a"}`)
	seen, _ := o["text_version"].(string)
	id, _ := o["id"].(string)
	if code != 201 || seen == "" || id == "" {
		t.Fatalf("hito con su marca: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/"+id, maint, `{"description":"b","text_version":"`+seen+`"}`); code != 200 || o["text_version"] == seen {
		t.Fatalf("con la marca de ahora: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/"+id, maint, `{"description":"pisada","text_version":"`+seen+`"}`); code != 409 || errCode(o) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/"+id, maint, `{"description":"c"}`); code != 200 || o["description"] != "c" {
		t.Fatalf("sin marca: %d %v", code, o)
	}
}
