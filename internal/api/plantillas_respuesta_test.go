package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestReplyTemplatesAPI(t *testing.T) {
	f := setup(t)
	const route = "/api/v1/projects/acme/cerrado/reply-templates"
	owner := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)

	if code, obj, _ := f.send("POST", route, reader, `{"title":"x","body":"y"}`); code != 403 {
		t.Fatalf("sin project.settings: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", route, owner, `{"title":"Duplicado","body":"Es como {proyecto}#{numero}, @{autor}."}`)
	if code != 201 || obj["scope"] != "project" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	code, _, list := f.send("GET", route+"?number=4&author=beto", reader, "")
	if code != 200 || len(list) != 1 {
		t.Fatalf("listar: %d %v", code, list)
	}
	if got := list[0].(map[string]any)["text"]; got != "Es como acme/cerrado#4, @beto." {
		t.Fatalf("variables: %v", got)
	}
	if code, obj, _ := f.send("PATCH", route+"/"+id, owner, `{"body":"otro"}`); code != 200 || obj["title"] != "Duplicado" {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", route+"/"+id, owner, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
	if code, _, _ := f.send("DELETE", route+"/"+id, owner, ""); code != 404 {
		t.Fatalf("borrar dos veces: %d", code)
	}
}

func TestOrgReplyTemplatesAPI(t *testing.T) {
	f := withAccounts(t)
	// El agente es de la organización sin ser quien la mantiene: se le niega con 403, no como si no existiera.
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const route = "/api/v1/orgs/acme/reply-templates"
	owner := f.token(t, f.olga, f.olga, authz.OrgRead, authz.OrgDefaults)
	reader := f.token(t, f.ana, f.ana, authz.OrgRead)
	agent := f.token(t, f.bot, f.ana, authz.OrgRead, authz.OrgDefaults)

	for _, who := range []string{reader, agent} {
		if code, obj, _ := f.send("POST", route, who, `{"title":"x","body":"y"}`); code != 403 {
			t.Fatalf("sin poder escribirlas: %d %v", code, obj)
		}
	}
	code, obj, _ := f.send("POST", route, owner, `{"title":"Gracias","body":"Gracias, @{autor}."}`)
	if code != 201 || obj["scope"] != "organization" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	code, obj, _ = f.send("GET", route, reader, "")
	if data, _ := obj["data"].([]any); code != 200 || len(data) != 1 {
		t.Fatalf("listar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", route+"/"+id, owner, `{"body":"otro"}`); code != 200 || obj["title"] != "Gracias" {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", route+"/"+id, owner, ""); code != 204 {
		t.Fatalf("borrar: %d", code)
	}
}
