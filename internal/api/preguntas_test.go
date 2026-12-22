package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestQuestionPermissions(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"

	if code, _, _ := f.send("POST", priv+"/questions", reader, `{"agent":"uno","question":"¿?"}`); code != 403 {
		t.Fatalf("token de solo lectura: %d", code)
	}
	code, obj, _ := f.send("POST", priv+"/questions", bot, `{"question":"¿Borro la tabla?","options":["sí","no"],"blocked":true}`)
	if code != 201 || obj["agent"] != "claude-ana" || obj["state"] != "waiting" || obj["retry_after_seconds"] == nil {
		t.Fatalf("preguntar: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	// Ningún token responde: no hay ruta.
	for _, m := range []string{"POST", "PUT", "PATCH"} {
		if code, _, _ := f.send(m, priv+"/questions/"+id, bot, `{"answer":"sí"}`); code != 404 && code != 405 {
			t.Errorf("%s respondió por API: %d", m, code)
		}
	}
	// Privado sin acceso: 404 en todo.
	for _, r := range [][3]string{{"GET", "/questions", ""}, {"GET", "/questions/" + id, ""}, {"DELETE", "/questions/" + id, ""}, {"POST", "/questions", `{"agent":"x","question":"¿?"}`}} {
		if code, _, _ := f.send(r[0], priv+r[1], beto, r[2]); code != 404 {
			t.Errorf("%s %s sin acceso: %d", r[0], r[1], code)
		}
	}
	// Público sin ser miembro: no las ve.
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", pub+"/questions", f.token(t, eva, eva, authz.ProjectRead), ""); code != 403 {
		t.Errorf("ver sin ser miembro: %d", code)
	}
	if code, obj, _ := f.send("GET", priv+"/questions/"+id, bot, ""); code != 200 || obj["question"] != "¿Borro la tabla?" {
		t.Fatalf("consultar: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", priv+"/questions/"+id, bot, ""); code != 204 {
		t.Fatalf("retirar: %d", code)
	}
}
