package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestQueueAttemptsAccess(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv, pub = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto"
	for _, base := range []string{priv, pub} {
		if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
		if code, obj, _ := f.send("PUT", base+"/issues/1/queue", ana, `{}`); code != 204 {
			t.Fatalf("poner: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"no sale"}`); code != 422 {
		t.Fatalf("un agente sin decir qué intentó: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"no sale","tried":"<b>reiniciar</b>"}`); code != 204 {
		t.Fatalf("soltar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", priv+"/issues/1/queue/attempts", ana, "")
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 1 {
		t.Fatalf("intentos: %d %v", code, obj)
	}
	if first, _ := data[0].(map[string]any); first["agent"] != f.bot.Handle || first["by"] != f.bot.Handle || first["outcome"] != "soltado" {
		t.Fatalf("intento: %v", first)
	}
	// Sin acceso al privado, 404; en el público, sin ser miembro, 403.
	if code, _, _ := f.send("GET", priv+"/issues/1/queue/attempts", beto, ""); code != 404 {
		t.Fatalf("sin acceso: %d", code)
	}
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := f.send("GET", pub+"/issues/1/queue/attempts", f.token(t, eva, eva, authz.ProjectRead), ""); code != 403 {
		t.Fatalf("sin ser miembro: %d", code)
	}
	// Quien lo vuelve a tomar lo recibe en la respuesta y en el encargo, como datos.
	code, obj, _ = f.send("POST", priv+"/queue/next", ana, `{"agent":"otro"}`)
	brief, _ := obj["brief"].(string)
	if list, _ := obj["attempts"].([]any); code != 200 || len(list) != 1 || !strings.Contains(brief, "ya se intentó antes") || !strings.Contains(brief, "no sale") {
		t.Fatalf("volver a tomar: %d %v", code, obj)
	}
}
