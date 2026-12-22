package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestQueuePermissions(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	writer := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	ana := f.token(t, f.ana, f.ana, writer...)
	beto := f.token(t, f.beto, f.beto, writer...)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)

	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	for _, base := range []string{priv, pub} {
		if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	// Un agente no mete nada en la cola, aunque tenga rol: lo decide una persona.
	if code, _, _ := f.send("PUT", priv+"/issues/1/queue", bot, `{}`); code != 403 {
		t.Fatalf("poner como agente: %d", code)
	}
	for _, base := range []string{priv, pub} {
		if code, obj, _ := f.send("PUT", base+"/issues/1/queue", ana, `{"priority":"alta"}`); code != 204 {
			t.Fatalf("poner: %d %v", code, obj)
		}
	}
	// Privado sin acceso: 404 en todo, como si no existiera.
	for _, r := range [][3]string{
		{"GET", "/queue", ""}, {"POST", "/queue/next", `{"agent":"uno"}`}, {"PUT", "/issues/1/queue", `{}`},
		{"DELETE", "/issues/1/queue", ""}, {"POST", "/issues/1/queue/release", `{"reason":"x"}`},
	} {
		if code, _, _ := f.send(r[0], priv+r[1], beto, r[2]); code != 404 {
			t.Errorf("%s %s sin acceso: %d", r[0], r[1], code)
		}
	}
	// Público sin ser miembro: ni ver la cola ni tomar de ella.
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, eva, eva, authz.ProjectRead, authz.ProjectComment)
	if code, _, _ := f.send("GET", pub+"/queue", outsider, ""); code != 403 {
		t.Fatalf("ver sin ser miembro: %d", code)
	}
	if code, _, _ := f.send("POST", pub+"/queue/next", outsider, `{"agent":"uno"}`); code != 403 {
		t.Fatalf("tomar sin ser miembro: %d", code)
	}
	// Sin el permiso de comentar no se toma.
	if code, _, _ := f.send("POST", priv+"/queue/next", reader, `{"agent":"uno"}`); code != 403 {
		t.Fatalf("token de solo lectura: %d", code)
	}
	// Una persona dice su agente, y no vale la cuenta de otro.
	for _, body := range []string{`{}`, `{"agent":"beto"}`} {
		if code, obj, _ := f.send("POST", priv+"/queue/next", ana, body); code != 422 || errCode(obj) != "invalid_agent" {
			t.Fatalf("nombre %s: %d %v", body, code, obj)
		}
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, "")
	if code != 200 || obj["taken"] != true || obj["agent"] != "claude-ana" || obj["brief"] == "" {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", ana, `{"agent":"otro"}`); code != 200 || obj["taken"] != false {
		t.Fatalf("ya no queda: %d %v", code, obj)
	}
	// Otro agente con el token de su persona no renueva lo que tiene este.
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/renew", ana, `{"agent":"otro"}`); code != 409 {
		t.Fatalf("renovar lo de otro: %d %v", code, obj)
	}
	// Quien responde por el agente sí lo suelta.
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", ana, `{"reason":"lo hago yo"}`); code != 204 {
		t.Fatalf("soltar como responsable: %d %v", code, obj)
	}
}
