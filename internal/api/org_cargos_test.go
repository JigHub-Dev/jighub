package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Los cargos los lee un miembro; de una organización ajena, abierta o privada, no se ven, y no hay forma de darlos por la API.
func TestAPICargosDeOrganizacion(t *testing.T) {
	f := setup(t)
	for slug, private := range map[string]bool{"otra": true, "abierta": false} {
		if _, err := f.q.CreateOrg(context.Background(), store.CreateOrgParams{Slug: slug, Name: slug, Private: private}); err != nil {
			t.Fatal(err)
		}
	}
	tok := f.token(t, f.beto, f.beto, authz.OrgRead)
	if code, _, _, _ := f.get("/api/v1/orgs/acme/duties", tok); code != 200 {
		t.Errorf("miembro: %d", code)
	}
	for _, slug := range []string{"otra", "abierta"} {
		if code, _, _, _ := f.get("/api/v1/orgs/"+slug+"/duties", tok); code != 404 {
			t.Errorf("sin ser de la organización %s: %d", slug, code)
		}
	}
	if code, _, _ := f.send("POST", "/api/v1/orgs/acme/duties", tok, `{"duty":"billing","handle":"beto"}`); code != 404 && code != 405 {
		t.Errorf("dar un cargo por la API: %d", code)
	}
}
