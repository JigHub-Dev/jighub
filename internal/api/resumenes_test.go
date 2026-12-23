package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La persona pide, su agente lee y publica; la persona no escribe el resumen y lo borrado retira el texto.
func TestResumenDeConversacion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment}
	bot, ana := f.token(t, f.bot, f.ana, perms...), f.token(t, f.ana, f.ana, perms...)
	const issues = "/api/v1/projects/acme/abierto/issues"
	const route = issues + "/1/summary"
	if code, o, _ := f.send("POST", issues, ana, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	code, o, _ := f.send("POST", issues+"/1/comments", bot, `{"body":"primero"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	first := o["id"].(string)

	if code, o, _ := f.send("POST", route+"/request", ana, ""); code != 204 {
		t.Fatalf("pedir: %d %v", code, o)
	}
	if code, _, list := f.send("GET", "/api/v1/user/summary-requests", bot, ""); code != 200 || len(list) != 1 {
		t.Fatalf("su agente ve la petición: %d %v", code, list)
	}
	code, o, _ = f.send("GET", route+"/source", bot, "")
	if code != 200 || len(o["comments"].([]any)) != 1 {
		t.Fatalf("leer: %d %v", code, o)
	}
	body := `{"body":"Se acordó X.","read_at":"` + o["read_at"].(string) + `"}`
	if code, o, _ := f.send("PUT", route, ana, body); code != 403 {
		t.Fatalf("una persona no escribe el resumen: %d %v", code, o)
	}
	code, o, _ = f.send("PUT", route, bot, body)
	if code != 200 {
		t.Fatalf("publicar: %d %v", code, o)
	}
	if s := o["summary"].(map[string]any); s["agent"] != "claude-ana" || s["responsible"] != "ana" {
		t.Fatalf("de quién es: %v", s)
	}
	if code, o, _ := f.send("GET", route, ana, ""); code != 200 || o["requested"] != false {
		t.Fatalf("publicar atiende la petición: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", issues+"/1/comments/"+first, bot, ""); code != 204 {
		t.Fatalf("borrar el comentario: %d %v", code, o)
	}
	_, o, _ = f.send("GET", route, ana, "")
	if s := o["summary"].(map[string]any); s["withdrawn"] != true || s["body"] != "" {
		t.Fatalf("lo borrado retira el texto: %v", s)
	}
	if code, o, _ := f.send("DELETE", route, ana, ""); code != 204 {
		t.Fatalf("quien responde por el agente lo borra: %d %v", code, o)
	}
	if _, o, _ := f.send("GET", route, ana, ""); o["summary"] != nil {
		t.Fatalf("queda: %v", o)
	}
}
