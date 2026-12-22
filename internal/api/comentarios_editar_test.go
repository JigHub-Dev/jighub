package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Editar un comentario por la API: solo el propio, con project.comment, en su issue y no la descripción.
func TestEditarComentarioDeUnIssue(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto/issues"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	writer := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)

	for _, title := range []string{"Uno", "Dos"} {
		if code, o, _ := f.send("POST", base, maint, `{"title":"`+title+`","body":"descripción"}`); code != 201 {
			t.Fatalf("abrir: %d %v", code, o)
		}
	}
	code, o, _ := f.send("POST", base+"/1/comments", writer, `{"body":"con errata"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	one := base + "/1/comments/" + o["id"].(string)

	if code, o, _ := f.send("PATCH", one, "", `{"body":"x"}`); code != 401 {
		t.Fatalf("sin token: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", one, reader, `{"body":"x"}`); code != 403 {
		t.Fatalf("token sin project.comment: %d %v", code, o)
	}
	// Ni quien mantiene cambia por aquí lo que escribió otra persona.
	if code, o, _ := f.send("PATCH", one, maint, `{"body":"x"}`); code != 403 || errCode(o) != "forbidden" {
		t.Fatalf("comentario ajeno: %d %v", code, o)
	}
	// En otro issue ese id no existe.
	if code, o, _ := f.send("PATCH", base+"/2/comments/"+o["id"].(string), writer, `{"body":"x"}`); code != 404 {
		t.Fatalf("otro issue: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", one, writer, `{"body":"sin errata"}`); code != 200 || o["body"] != "sin errata" {
		t.Fatalf("editar lo propio: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", one, writer, `{"body":"   "}`); code != 422 {
		t.Fatalf("vacío: %d %v", code, o)
	}
	// Con el issue bloqueado, quien no hace triaje no edita.
	if code, o, _ := f.send("PATCH", base+"/1", maint, `{"locked":true}`); code != 200 {
		t.Fatalf("bloquear: %d %v", code, o)
	}
	if code, o, _ := f.send("PATCH", one, writer, `{"body":"tarde"}`); code != 403 || errCode(o) != "locked" {
		t.Fatalf("bloqueado: %d %v", code, o)
	}
}
