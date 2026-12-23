package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Fija quien puede entrar cambios; lo borrado deja de enseñarse.
func TestComentarioFijado(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	talker := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	const issues = "/api/v1/projects/acme/abierto/issues"
	const route = issues + "/1/pin"
	if code, o, _ := f.send("POST", issues, talker, `{"title":"Uno","body":"descripción"}`); code != 201 {
		t.Fatalf("abrir: %d %v", code, o)
	}
	code, o, _ := f.send("POST", issues+"/1/comments", bot, `{"body":"la respuesta es esta"}`)
	if code != 201 {
		t.Fatalf("comentar: %d %v", code, o)
	}
	id := o["id"].(string)
	if code, o, _ := f.send("PUT", route, talker, `{"comment_id":"`+id+`"}`); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	if code, o, _ := f.send("PUT", route, bot, `{"comment_id":"`+id+`"}`); code != 200 || o["pin"].(map[string]any)["comment_id"] != id {
		t.Fatalf("fijar: %d %v", code, o)
	}
	if code, o, _ := f.send("DELETE", issues+"/1/comments/"+id, bot, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", route, talker, ""); code != 200 || o["pin"] != nil {
		t.Fatalf("lo borrado no se enseña: %d %v", code, o)
	}
}
