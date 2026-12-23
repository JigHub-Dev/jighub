package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Sin la marca no; con ella, solo mientras quien responde por el agente sea dueño; y nunca para abrir la visibilidad.
func TestAjustesDeOrganizacionConTokenDeAgente(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withTools(t)
	ctx := context.Background()
	role := func(u store.User, r string) {
		t.Helper()
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	role(f.ana, "owner")
	role(f.bot, "contributor")
	const defaults, links, body = "/api/v1/orgs/acme/new-projects", "/api/v1/orgs/acme/autolinks", `{"prefix":"JIRA-","url_template":"https://ejemplo.com/<num>"}`

	sin := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	for _, r := range [][3]string{{"PUT", defaults, `{"sections_off":["wiki"]}`}, {"POST", links, body}, {"PUT", "/api/v1/orgs/acme/discussions-project", `{"project":""}`}} {
		if code, _, _ := f.send(r[0], r[1], sin, r[2]); code != 403 {
			t.Errorf("sin la marca: %s %s contestó %d", r[0], r[1], code)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.OrgDefaults)
	if code, obj, _ := f.send("PUT", defaults, bot, `{"sections_off":["wiki"]}`); code != 200 {
		t.Fatalf("ajustes: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", links, bot, body)
	if code != 201 {
		t.Fatalf("referencia: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", defaults, bot, `{"visibility":"public"}`); code != 403 {
		t.Errorf("abrir la visibilidad con un token: %d %v", code, obj)
	}

	role(f.ana, "maintainer")
	if code, _, _ := f.send("PUT", defaults, bot, `{"sections_off":[]}`); code != 403 {
		t.Errorf("con el responsable sin ser dueño: %d", code)
	}
	if code, _, _ := f.send("DELETE", links+"/"+obj["id"].(string), bot, ""); code != 403 {
		t.Errorf("borrar con el responsable sin ser dueño: %d", code)
	}
}
