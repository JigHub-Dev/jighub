package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func init() {
	escrituras["PUT /api/v1/orgs/{org}/on-profile"] = struct{ api, web string }{"user.profile", "sesión, sobre la pertenencia propia; solo miembros"}
}

// Cada cual decide lo suyo: con la marca y siendo de la organización.
func TestAPIOrganizacionEnMiPerfil(t *testing.T) {
	f := withAccounts(t)
	f.withCommunity()
	const path = "/api/v1/orgs/acme/on-profile"
	if code, _, _ := f.send("PUT", path, f.token(t, f.olga, f.olga, authz.OrgRead), `{"on_profile":true}`); code != 403 {
		t.Errorf("sin la marca: %d", code)
	}
	olga := f.token(t, f.olga, f.olga, authz.OrgRead, authz.UserProfile)
	if code, obj, _ := f.send("PUT", path, olga, `{"on_profile":true}`); code != 200 || obj["on_profile"] != true {
		t.Errorf("enseñar: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", "/api/v1/orgs/no-existe/on-profile", olga, `{"on_profile":true}`); code != 404 {
		t.Errorf("ajena: %d", code)
	}
	out := f.token(t, f.out, f.out, authz.OrgRead, authz.UserProfile)
	if code, _, _ := f.send("PUT", path, out, `{"on_profile":true}`); code != 404 {
		t.Errorf("quien no es de la organización: %d", code)
	}
}
