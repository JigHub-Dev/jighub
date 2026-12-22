package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestReferenciasDeOrganizacionYEdicionAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	const orgList = "/api/v1/orgs/acme/autolinks"
	const priv = "/api/v1/projects/acme/cerrado/autolinks" // ana lo mantiene; carla no es de la organización

	org, err := f.q.GetOrgBySlug(context.Background(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.InsertOrgAutolink(context.Background(), store.InsertOrgAutolinkParams{OrgID: org.ID, Prefix: "CRM-", UrlTemplate: "https://crm.example/<num>"}); err != nil {
		t.Fatal(err)
	}
	member := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead, authz.ProjectSettings)
	carla, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, carla, carla, authz.OrgRead)
	if code, obj, _ := f.send("GET", orgList, member, ""); code != 200 || len(obj["data"].([]any)) != 1 {
		t.Fatalf("un miembro las lee: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", orgList, outsider, ""); code != 404 {
		t.Fatalf("quien no es de la organización las lee: %d %v", code, obj)
	}

	code, obj, _ := f.send("POST", priv, member, `{"prefix":"JIRA-","url_template":"https://uno.example/<num>"}`)
	if code != 201 {
		t.Fatalf("alta: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if code, _, _ := f.send("POST", priv, member, `{"prefix":"OT-","url_template":"https://ot.example/<num>"}`); code != 201 {
		t.Fatalf("segunda alta: %d", code)
	}
	if code, obj, _ := f.send("PATCH", priv+"/"+id, member, `{"url_template":"https://dos.example/<num>"}`); code != 200 || obj["prefix"] != "JIRA-" || obj["url_template"] != "https://dos.example/<num>" {
		t.Fatalf("editar: %d %v", code, obj)
	}
	for body, want := range map[string]int{
		`{"prefix":"OT-"}`:                       409,
		`{"url_template":"javascript:alert(1)"}`: 400,
	} {
		if code, obj, _ := f.send("PATCH", priv+"/"+id, member, body); code != want {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, _, _ := f.send("PATCH", priv+"/"+id, reader, `{"prefix":"X-"}`); code != 403 {
		t.Fatalf("editar sin permiso: %d", code)
	}
}
