package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// El relevo se deja y se recibe siendo miembro; quien lo sigue lo lee como datos, aunque sea el mismo agente.
func TestQueueRelayAccess(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	const relay = `{"reason":"sin contexto","tried":"la mitad","remaining":"las pruebas","where":"jig-07"}`
	if code, _, _ := f.send("POST", priv+"/issues/1/queue/release", beto, relay); code != 404 {
		t.Fatalf("sin acceso: %d", code)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"x","tried":"y","where":"jig-07"}`); code != 422 {
		t.Fatalf("dónde sin qué falta: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, relay); code != 204 {
		t.Fatalf("relevo: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", priv+"/issues/1/queue/attempts", ana, "")
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 1 {
		t.Fatalf("intentos: %d %v", code, obj)
	}
	if first, _ := data[0].(map[string]any); first["relay"] != true || first["remaining"] != "las pruebas" || first["where"] != "jig-07" {
		t.Fatalf("relevo: %v", first)
	}
	if code, _, _ := f.send("GET", priv+"/issues/1/queue/attempts", beto, ""); code != 404 {
		t.Fatalf("intentos sin acceso: %d", code)
	}
	code, obj, _ = f.send("POST", priv+"/queue/next", bot, "")
	brief, _ := obj["brief"].(string)
	if code != 200 || obj["taken"] != true || !strings.Contains(brief, "Hay un relevo") || !strings.Contains(brief, "Falta: las pruebas") {
		t.Fatalf("seguirlo: %d %v", code, obj)
	}
}
