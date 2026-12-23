package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// El tipo de issue que borra un agente vuelve a sus issues; eliminarlo para siempre es de personas.
func TestPapeleraDeOrganizacion(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a
	f.withIssues()
	ctx := context.Background()
	for u, role := range map[*store.User]string{&f.ana: "owner", &f.bot: "maintainer"} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.OrgRead, authz.OrgIssueTypes, authz.OrgProperties, authz.ProjectRead, authz.ProjectLand, authz.ProjectComment}
	bot := f.token(t, f.bot, f.ana, perms...)
	persona := f.token(t, f.ana, f.ana, perms...)
	const org = "/api/v1/orgs/acme"

	pide := func(want int, method, path, tok, body string) map[string]any {
		t.Helper()
		code, obj, _ := f.send(method, path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
		return obj
	}
	pide(201, "POST", org+"/issue-types", persona, `{"name":"Deuda","color":"6b7280"}`)
	const issues = "/api/v1/projects/acme/cerrado/issues"
	pide(201, "POST", issues, persona, `{"title":"uno"}`)
	pide(200, "PATCH", issues+"/1", persona, `{"type":"Deuda"}`)

	pide(200, "DELETE", org+"/issue-types/Deuda?confirm=true", bot, "")
	list := pide(200, "GET", org+"/removed", bot, "")["data"].([]any)
	if len(list) != 1 {
		t.Fatalf("papelera: %v", list)
	}
	id := list[0].(map[string]any)["id"].(string)
	if got := pide(403, "DELETE", org+"/removed/"+id, bot, ""); errCode(got) != "people_only" {
		t.Fatalf("un agente no elimina para siempre: %v", got)
	}
	pide(200, "POST", org+"/removed/"+id+"/restore", bot, "")
	if got := pide(200, "GET", issues+"/1", persona, ""); got["type"] != "Deuda" {
		t.Fatalf("el issue recupera su tipo: %v", got["type"])
	}
	pide(200, "DELETE", org+"/issue-types/Deuda?confirm=true", persona, "")
	if list := pide(200, "GET", org+"/removed", persona, "")["data"].([]any); len(list) != 0 {
		t.Fatalf("lo que borra una persona no va a la papelera: %v", list)
	}

	// La propiedad: su valor puesto no lo quita un agente editando la lista, y borrada vuelve con él.
	const defs, priv = org + "/properties", "/api/v1/projects/acme/cerrado/properties"
	pide(201, "POST", defs, persona, `{"name":"criticidad","type":"list","options":["alta","baja"]}`)
	pide(200, "PATCH", org+"/property-values", f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead, authz.ProjectSettings), `{"projects":["cerrado"],"properties":{"criticidad":"alta"}}`)
	valor := func() any {
		t.Helper()
		v, _ := pide(200, "GET", priv, persona, "")["properties"].(map[string]any)
		return v["criticidad"]
	}
	if got := pide(403, "PUT", defs+"/criticidad", bot, `{"name":"criticidad","type":"list","options":["baja"]}`); errCode(got) != "people_only" {
		t.Fatalf("quitar un valor puesto: %v", got)
	}
	pide(204, "PUT", defs+"/criticidad", bot, `{"name":"criticidad","type":"list","options":["alta","baja","media"]}`)
	pide(204, "DELETE", defs+"/criticidad", bot, "")
	list = pide(200, "GET", org+"/removed", bot, "")["data"].([]any)
	if len(list) != 1 {
		t.Fatalf("papelera: %v", list)
	}
	pide(200, "POST", org+"/removed/"+list[0].(map[string]any)["id"].(string)+"/restore", bot, "")
	if got := valor(); got != "alta" {
		t.Fatalf("la propiedad recupera su valor: %v", got)
	}
}
