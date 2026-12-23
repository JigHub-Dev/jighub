package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Sin ser dueña con la marca no se toca la imagen, ni la de otra organización.
func TestAPIImagenDeOrganizacionPideDuena(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withTools(t)
	f.withCommunity()
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true}); err != nil {
		t.Fatal(err)
	}
	owner := f.token(t, f.ana, f.ana, authz.OrgProfile)
	for _, method := range []string{"PUT", "DELETE"} {
		if code, _, _ := f.send(method, "/api/v1/orgs/acme/image", f.token(t, f.beto, f.beto, authz.OrgProfile), `{"content_base64":"aGk="}`); code != 403 {
			t.Errorf("%s de quien no es dueño: %d", method, code)
		}
		if code, _, _ := f.send(method, "/api/v1/orgs/otra/image", owner, `{"content_base64":"aGk="}`); code != 404 {
			t.Errorf("%s en otra organización: %d", method, code)
		}
	}
	if code, obj, _ := f.send("DELETE", "/api/v1/orgs/acme/image", owner, ""); code != 204 {
		t.Errorf("quitar: %d %v", code, obj)
	}
}
