package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// Los ajustes de las notas de versión por API, que es lo que usan MCP y `jh`: un agente sin project.settings los lee y no los
// cambia.
func TestAjustesDeNotasDeUnAgenteSinPermiso(t *testing.T) {
	f := setup(t)
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub)
	f.maintains(t, f.bot, f.pub)
	const url = "/api/v1/projects/acme/abierto/release-note-settings"
	agente := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand)
	body := `{"sections":[],"exclude":["interno"]}`
	if code, o, _ := f.send("PUT", url, agente, body); code != http.StatusForbidden {
		t.Fatalf("sin project.settings: %d %v", code, o)
	}
	if code, o, _, _ := f.get(url, agente); code != http.StatusOK || o["default"] != true {
		t.Fatalf("lo lee: %d %v", code, o)
	}
	conPermiso := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, o, _ := f.send("PUT", url, conPermiso, body); code != http.StatusOK {
		t.Fatalf("con project.settings: %d %v", code, o)
	}
}
