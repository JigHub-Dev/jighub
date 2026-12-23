package terminal

import (
	"testing"

	"jighub/internal/authz"
)

// jh nombra los roles igual que el servidor.
func TestRolDichoComoEnElServidor(t *testing.T) {
	for _, r := range []authz.Role{authz.RoleReader, authz.RoleContributor, authz.RoleMaintainer, authz.RoleOwner} {
		if got := rolDicho(string(r)); got != r.Label() {
			t.Errorf("%s: %q, en el servidor %q", r, got, r.Label())
		}
	}
}
