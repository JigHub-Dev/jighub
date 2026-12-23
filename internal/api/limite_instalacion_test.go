package api

import "testing"

// Sin nada puesto por la administración (limits nil) rige la configuración.
func TestLimitesSinAdministracion(t *testing.T) {
	a := &API{d: Deps{TokenPerMinute: 600, AnonPerMinute: 60}, orgAgentsPerMinute: 6000, orgPerMinute: 3000}
	for name, got := range map[string][2]int{
		"token": {a.tokenLimit(), 600}, "anonymous": {a.anonLimit(), 60}, "org_agents": {a.orgAgentsLimit(), 6000},
		"org": {a.orgLimit(), 3000}, "mcp": {a.mcpLimit(), 0},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %d, se esperaba %d", name, got[0], got[1])
		}
	}
}
