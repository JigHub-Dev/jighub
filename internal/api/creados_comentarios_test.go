package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Quien comenta recibe el id y el enlace web del comentario, sin otra llamada.
func TestComentarDevuelveIDYEnlace(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	if code, o, _ := f.send("POST", base, tok, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	code, o, _ := f.send("POST", base+"/1/comments", tok, `{"body":"visto"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	id, _ := o["id"].(string)
	url, _ := o["url"].(string)
	if id == "" || !strings.HasSuffix(url, "/acme/abierto/issues/1#c-"+id) {
		t.Fatalf("id y url del comentario: %v", o)
	}
}
