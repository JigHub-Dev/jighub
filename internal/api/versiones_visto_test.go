package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Dos editan las notas del mismo borrador: con `text_version`, el segundo no pisa al primero.
func TestNotasDeVersionNoSePisan(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	const base = "/api/v1/projects/acme/abierto/releases"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)

	code, o, _ := f.send("POST", base, maint, `{"tag":"v0.1","tx":4,"notes":"uno"}`)
	seen, _ := o["text_version"].(string)
	if code != 201 || seen == "" {
		t.Fatalf("borrador con su marca: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/v0.1", maint, `{"notes":"dos","text_version":"`+seen+`"}`); code != 200 || o["text_version"] == seen {
		t.Fatalf("con la marca de ahora: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", base+"/v0.1", maint, `{"notes":"pisadas","text_version":"`+seen+`"}`); code != 409 || errCode(o) != "text_changed" {
		t.Fatalf("marca vieja: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", base+"/v0.1", maint, ""); o["notes"] != "dos" {
		t.Fatalf("no cambió nada: %v", o)
	}
	// Sin marca sigue valiendo, como antes.
	if code, o, _ := f.send("PATCH", base+"/v0.1", maint, `{"notes":"tres"}`); code != 200 || o["notes"] != "tres" {
		t.Fatalf("sin marca: %d %v", code, o)
	}
}
