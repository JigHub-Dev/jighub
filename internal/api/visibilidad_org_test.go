package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["PUT /api/v1/orgs/{org}/visibility"] = struct{ api, web string }{"org.visibility", "org.settings, como su presentación"}
}

// La visibilidad pide la marca y ser dueña; de fuera no se ve, y con algo público no se hace privada.
func TestAPIVisibilidadDeOrganizacion(t *testing.T) {
	f := withAccounts(t)
	ctx := context.Background()
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: f.beto.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/visibility"
	for name, token := range map[string]string{
		"sin la marca": f.token(t, f.olga, f.olga, authz.OrgRead),
		"no es dueña":  f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgVisibility),
		"otra dueña":   f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgVisibility),
	} {
		if code, _, _ := f.send("PUT", path, token, `{"private":false}`); code != 403 && code != 404 {
			t.Errorf("%s cambia: %d", name, code)
		}
	}
	olga := f.token(t, f.olga, f.olga, authz.OrgRead, authz.OrgVisibility)
	if code, obj, _ := f.send("PUT", path, olga, `{"private":false}`); code != 200 || obj["private"] != false {
		t.Fatalf("hacer pública: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", path, olga, `{"private":true}`); code != 200 {
		t.Errorf("hacer privada: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", path, olga, `{}`); code != 400 {
		t.Errorf("sin private: %d", code)
	}
}
