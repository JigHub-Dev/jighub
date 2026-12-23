package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Salir pide la marca; no salen ni un agente ni un dueño, y nadie saca a otra cuenta.
func TestAPISalirDeOrganizacion(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withTools(t)
	ctx := context.Background()
	for u, r := range map[store.User]string{f.ana: "owner", f.bot: "contributor"} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/membership"
	beto := f.token(t, f.beto, f.beto, authz.OrgLeave)
	if code, _, _ := f.send("DELETE", path, f.token(t, f.beto, f.beto, authz.OrgRead), ""); code != 403 {
		t.Errorf("sin la marca: %d", code)
	}
	if code, _, _ := f.send("DELETE", path, f.token(t, f.bot, f.ana, authz.OrgLeave), ""); code != 403 {
		t.Errorf("un agente: %d", code)
	}
	if code, _, _ := f.send("DELETE", path, f.token(t, f.ana, f.ana, authz.OrgLeave), ""); code != 403 {
		t.Errorf("la dueña: %d", code)
	}
	if code, _, _ := f.send("DELETE", "/api/v1/orgs/otra/membership", beto, ""); code != 404 {
		t.Errorf("una organización ajena: %d", code)
	}
	if code, obj, _ := f.send("DELETE", path, beto, ""); code != 204 {
		t.Fatalf("salir: %d %v", code, obj)
	}
	if _, err := f.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: f.org.ID, UserID: f.beto.ID}); err == nil {
		t.Error("beto sigue dentro")
	}
	if _, err := f.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: f.org.ID, UserID: f.ana.ID}); err != nil {
		t.Errorf("la dueña se fue: %v", err)
	}
}
