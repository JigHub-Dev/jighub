package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElResumenDeSeguridadPorLaAPI(t *testing.T) {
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
	f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand) // amplio: escribe y sin lista
	const path = "/api/v1/orgs/acme/security-summary"

	marcado := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgSecurityRead)
	code, body, _, _ := f.get(path, marcado)
	if code != 200 {
		t.Fatalf("dueña con el permiso: %d %v", code, body)
	}
	if got := slugs(body["without_strong_auth"].([]any), "account"); len(got) != 2 {
		t.Errorf("sin segundo paso: %v", got)
	}
	var beto bool
	for _, v := range body["broad_access"].([]any) {
		x := v.(map[string]any)
		if x["account"] == "beto" {
			beto = true
			if x["name"] != nil {
				t.Errorf("el nombre de un token personal no sale: %v", x)
			}
		}
	}
	if !beto {
		t.Errorf("falta el token amplio de beto: %v", body["broad_access"])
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
