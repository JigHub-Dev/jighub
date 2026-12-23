package community_test

import (
	"strings"
	"testing"

	"jighub/internal/community"
)

func TestContactoDeOrganizacion(t *testing.T) {
	c, err := community.CleanOrgContact("  Santiago,   Chile ", " equipo@ejemplo.org ")
	if err != nil || c.Location != "Santiago, Chile" || c.Email != "equipo@ejemplo.org" {
		t.Fatalf("limpio: %+v %v", c, err)
	}
	for _, bad := range []string{"no-es-correo", "Ana <ana@ejemplo.org>", "a@b.cl, c@d.cl"} {
		if _, err := community.CleanOrgContact("", bad); err == nil {
			t.Errorf("%q no debía pasar", bad)
		}
	}
	if _, err := community.CleanOrgContact(strings.Repeat("x", community.MaxOrgLocation+1), ""); err == nil {
		t.Error("un lugar demasiado largo no debía pasar")
	}
}
