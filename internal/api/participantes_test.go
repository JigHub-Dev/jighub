package api_test

import (
	"context"
	"testing"

	"jighub/internal/store"
)

// Sale quien abrió y quien comentó, una vez cada uno; lo borrado deja de contar.
func TestParticipantesDeUnaConversacion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	ana := f.token(t, f.ana, f.ana, "project.read", "project.comment")
	bot := f.token(t, f.bot, f.ana, "project.read", "project.comment")
	const issues = "/api/v1/projects/acme/abierto/issues"
	if code, o, _ := f.send("POST", issues, ana, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	code, o, _ := f.send("POST", issues+"/1/comments", bot, `{"body":"mirado"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	id := o["id"].(string)
	code, o, _ = f.send("GET", issues+"/1/participants", ana, "")
	if code != 200 {
		t.Fatalf("participantes: %d %v", code, o)
	}
	list := o["participants"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["author"] != true || list[1].(map[string]any)["kind"] != "agent" {
		t.Fatalf("participantes: %v", list)
	}
	if code, o, _ := f.send("DELETE", issues+"/1/comments/"+id, bot, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", issues+"/1/participants", ana, ""); code != 200 || len(o["participants"].([]any)) != 1 {
		t.Fatalf("lo borrado no cuenta: %d %v", code, o)
	}
}
