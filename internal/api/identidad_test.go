package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElEstadoDeIdentidadSoloLoVeSuDuena(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withToolsJig(t, jigHandler)
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/identity"

	code, body, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgSecurityRead))
	if code != 200 {
		t.Fatalf("dueña con el permiso: %d %v", code, body)
	}
	if body["sso"] != nil {
		t.Errorf("sin conexión: %v", body["sso"])
	}
	if scim, _ := body["scim"].(map[string]any); scim["state"] != "off" {
		t.Errorf("scim: %v", body["scim"])
	}
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.OrgRead)); code != 403 {
		t.Errorf("sin marcar el permiso: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgSecurityRead)); code != 403 {
		t.Errorf("un miembro que no es dueño: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, carla, carla, authz.OrgRead, authz.OrgSecurityRead)); code != 403 && code != 404 {
		t.Errorf("la dueña de otra organización: %d", code)
	}
}
