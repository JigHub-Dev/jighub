package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El tope por organización suma los tokens de sus miembros; quien no es miembro no lo gasta.
func TestLimitePorOrganizacion(t *testing.T) {
	f := setup(t)
	f.a.SetOrgLimit(2)
	ana := f.token(t, f.ana, f.ana, authz.OrgRead)
	beto := f.token(t, f.beto, f.beto, authz.OrgRead)
	for i, tok := range []string{ana, beto, ana} {
		code, _, _, h := f.get("/api/v1/orgs/acme", tok)
		if want := []int{200, 200, 429}[i]; code != want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, code, want)
		}
		if code == 429 && h.Get("Retry-After") == "" {
			t.Fatal("falta Retry-After")
		}
	}
	if code, _, _, _ := f.get("/api/v1/projects", ana); code != 200 {
		t.Fatalf("las rutas que cruzan organizaciones no gastan ese cupo: %d", code)
	}
}
