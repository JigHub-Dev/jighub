package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Trasladar una discusión: se lleva respuestas, voto, respuesta aceptada y silencio; la de origen queda sin contenido y lleva
// a la nueva; de privado a público pide confirmarlo y no nombra el origen a quien no lo lee.
func TestAPITrasladarDiscusion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	const from = "/api/v1/projects/acme/cerrado/discussions"
	const to = "/api/v1/projects/acme/abierto/discussions"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)
	writer := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)

	code, obj, _ := f.send("POST", from, maint, `{"category":"preguntas","title":"¿Cómo se instala?","body":"Mira #7."}`)
	if code != http.StatusCreated {
		t.Fatalf("abrir: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", from+"/1/comments", maint, `{"body":"Con el instalador."}`)
	if code != http.StatusCreated {
		t.Fatalf("responder: %d %v", code, obj)
	}
	root, _ := obj["id"].(string)
	if code, obj, _ = f.send("POST", from+"/1/comments", maint, `{"body":"Y reinicia.","thread_id":"`+root+`"}`); code != http.StatusCreated {
		t.Fatalf("responder en el hilo: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PATCH", from+"/1", maint, `{"answer_comment_id":"`+root+`"}`); code != http.StatusOK {
		t.Fatalf("marcar la respuesta: %d %v", code, obj)
	}
	if code, obj, _ = f.send("POST", from+"/1/vote", maint, ""); code != http.StatusOK {
		t.Fatalf("votar: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PUT", from+"/1/subscription", maint, `{"state":"muted"}`); code != http.StatusOK {
		t.Fatalf("silenciar: %d %v", code, obj)
	}

	if code, _, _ = f.send("POST", from+"/1/transfer", writer, `{"project":"abierto","confirm_visibility":true}`); code != http.StatusForbidden {
		t.Fatalf("sin project.settings no se traslada: %d", code)
	}
	if code, _, _ = f.send("POST", from+"/1/transfer", agent, `{"project":"abierto","confirm_visibility":true}`); code == http.StatusCreated {
		t.Fatalf("un agente sin rol en los proyectos no traslada: %d", code)
	}
	if code, obj, _ = f.send("POST", from+"/1/transfer", maint, `{"project":"abierto"}`); code != http.StatusConflict || errCode(obj) != "confirm_visibility" {
		t.Fatalf("de privado a público se confirma: %d %v", code, obj)
	}
	if code, obj, _ = f.send("GET", from+"/1", maint, ""); code != http.StatusOK || obj["title"] != "¿Cómo se instala?" || obj["moved_to"] != nil {
		t.Fatalf("sin confirmar no cambia nada: %d %v", code, obj)
	}

	code, obj, _ = f.send("POST", from+"/1/transfer", maint, `{"project":"abierto","confirm_visibility":true}`)
	if code != http.StatusCreated || obj["number"] != float64(1) || obj["carried_comments"] != float64(2) || obj["category"] != "preguntas" {
		t.Fatalf("trasladar: %d %v", code, obj)
	}

	code, obj, _ = f.send("GET", to+"/1", outsider, "")
	body, _ := obj["body"].(string)
	if code != http.StatusOK || obj["title"] != "¿Cómo se instala?" || obj["votes"] != float64(1) || obj["answered"] != true || obj["comments"] != float64(2) {
		t.Fatalf("la nueva lo tiene todo: %d %v", code, obj)
	}
	if obj["moved_from"] != nil || strings.Contains(body, "cerrado") || !strings.Contains(body, "n.º 7") {
		t.Fatalf("quien no lee el origen no se entera de cuál es: %v %q", obj["moved_from"], body)
	}
	code, obj, _ = f.send("GET", to+"/1", maint, "")
	if moved, _ := obj["moved_from"].(map[string]any); code != http.StatusOK || moved["project"] != "cerrado" || obj["subscription"] != "muted" {
		t.Fatalf("quien lee el origen lo ve, y su silencio sigue: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", from+"/1", maint, "")
	if moved, _ := obj["moved_to"].(map[string]any); code != http.StatusOK || moved["project"] != "abierto" || moved["number"] != float64(1) {
		t.Fatalf("la de origen lleva a la nueva: %d %v", code, obj)
	}
	if obj["title"] == "¿Cómo se instala?" || obj["state"] != "cerrada" || obj["answered"] != false {
		t.Fatalf("la de origen queda sin contenido: %v", obj)
	}
	if code, obj, _ = f.send("POST", from+"/1/transfer", maint, `{"project":"abierto","confirm_visibility":true}`); code != http.StatusConflict {
		t.Fatalf("no se traslada dos veces: %d %v", code, obj)
	}
}
