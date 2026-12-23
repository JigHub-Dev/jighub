package vcuentas

import (
	"jighub/internal/accounts"
)

// ssoRuleText dice qué da una regla.
func ssoRuleText(r accounts.SSOGroupRule) string {
	out := ""
	if r.Role != "" {
		out = "Rol de " + r.Role.Label()
	}
	if r.Team != "" {
		if out != "" {
			out += " y "
		}
		out += "equipo " + r.TeamName
	}
	return out
}
