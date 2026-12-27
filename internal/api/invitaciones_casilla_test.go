package api_test

import (
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// A quien es dueña pero entró sin la casilla de los enlaces se le dice que falta en su token, no que pida un rol que ya tiene.
func TestAPIEnlaceSinCasillaDiceQueFalta(t *testing.T) {
	m := withAccounts(t)
	m.project(t, "cerrado")
	sin := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.OrgRead)
	for perm, path := range map[string]string{
		"project.invites": "/api/v1/projects/acme/cerrado/invite-links",
		"org.invites":     "/api/v1/orgs/acme/invite-links",
	} {
		for _, method := range []string{"GET", "POST"} {
			code, obj, _ := m.send(method, path, sin, `{"role":"reader"}`)
			raw := fmt.Sprint(obj)
			if code != 403 || !strings.Contains(raw, "token_permission") || !strings.Contains(raw, perm) {
				t.Errorf("%s %s: %d %s", method, path, code, raw)
			}
		}
	}
}
