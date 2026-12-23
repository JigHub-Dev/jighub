package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Un enlace de proyecto puede llevar la fecha del acceso que da; uno de organización, no. Quien es dueña de otra cosa no crea
// ni lee enlaces aquí, y el proyecto que no ve contesta como el que no existe.
func TestAPIEnlaceConAccesoQueCaduca(t *testing.T) {
	m := withAccounts(t)
	m.project(t, "cerrado")
	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.ProjectInvites, authz.OrgInvites)
	const path = "/api/v1/projects/acme/cerrado/invite-links"

	for _, body := range []string{`{"role":"contributor","access_until":"2001-01-01"}`, `{"role":"contributor","access_until":"mañana"}`} {
		if code, obj, _ := m.send("POST", path, olga, body); code != 400 {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}
	if code, obj, _ := m.send("POST", "/api/v1/orgs/acme/invite-links", olga, `{"role":"reader","access_until":"2999-01-01"}`); code != 400 {
		t.Errorf("la organización no caduca: %d %v", code, obj)
	}
	code, obj, _ := m.send("POST", path, olga, `{"role":"contributor","access_until":"2999-01-01"}`)
	if code != 201 || obj["access_expires_at"] != "2999-01-02T00:00:00Z" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	// Esta lista viene como un arreglo suelto.
	if code, raw := m.crudo(path, olga); code != 200 || strings.Count(raw, `"access_expires_at"`) != 1 {
		t.Errorf("la lista no dice la fecha: %d %s", code, raw)
	}
	fuera := m.token(t, m.out, m.out, authz.ProjectRead, authz.ProjectInvites)
	for _, method := range []string{"GET", "POST"} {
		if code, _, _ := m.send(method, path, fuera, `{"role":"reader"}`); code != 404 {
			t.Errorf("%s de una cuenta ajena: %d", method, code)
		}
	}
}
