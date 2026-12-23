package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Renovar dice cuántos comentarios de otros llegaron desde que se tomó; los propios no cuentan.
func TestQueueRenewCountsCommentsSinceTaken(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.UserRead) // «retomar» pide user.read
	const base = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	renew := func() any {
		t.Helper()
		code, obj, _ := f.send("POST", base+"/issues/1/queue/renew", bot, "")
		if code != 200 {
			t.Fatalf("renovar: %d %v", code, obj)
		}
		return obj["comments_since_taken"]
	}
	if got := renew(); got != nil {
		t.Fatalf("sin comentarios: %v", got)
	}
	for _, who := range []string{bot, ana} {
		if code, obj, _ := f.send("POST", base+"/issues/1/comments", who, `{"body":"Una nota"}`); code != 201 {
			t.Fatalf("comentar: %d %v", code, obj)
		}
	}
	if got := renew(); got != float64(1) {
		t.Fatalf("con uno de otro: %v", got)
	}
	// Quien perdió el contexto pide otra vez el encargo.
	if code, obj, _ := f.send("POST", base+"/issues/1/queue/renew", bot, `{"brief":true}`); code != 200 || obj["brief"] == nil {
		t.Fatalf("encargo otra vez: %d %v", code, obj)
	}
	// Reescribir la descripción se dice.
	if code, obj, _ := f.send("PATCH", base+"/issues/1", ana, `{"body":"Ahora de otra forma"}`); code != 200 {
		t.Fatalf("reescribir: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/queue/renew", bot, ""); code != 200 || obj["text_changed"] != true || obj["blocked"] != nil {
		t.Fatalf("renovar lo reescrito: %d %v", code, obj)
	}
	// El texto nuevo no lo aprobó nadie para agentes: no se entrega como encargo.
	if code, obj, _ := f.send("POST", base+"/issues/1/queue/renew", bot, `{"brief":true}`); code != 200 || obj["brief"] != nil {
		t.Fatalf("encargo de un texto reescrito: %d %v", code, obj)
	}
	// Retomar lo dice también: es lo primero que mira quien perdió el contexto.
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	queue, _ := obj["queue"].([]any)
	if code != 200 || len(queue) != 1 || queue[0].(map[string]any)["comments_since_taken"] != float64(1) {
		t.Fatalf("retomar: %d %v", code, obj)
	}
	// Cerrado por una persona: renovar lo dice, para que no siga.
	if code, obj, _ := f.send("PATCH", base+"/issues/1", ana, `{"state":"closed","state_reason":"not_planned"}`); code != 200 {
		t.Fatalf("cerrar: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", base+"/issues/1/queue/renew", bot, "")
	if e, _ := obj["error"].(map[string]any); code != 404 || !strings.Contains(fmt.Sprint(e["message"]), "ya está cerrado") {
		t.Fatalf("renovar lo cerrado: %d %v", code, obj)
	}
}
