package accounts

import "jighub/internal/authz"

// Los equipos por la API, jh y MCP. Con un token hace falta org.teams, que la persona marca, y un agente no puede usarlos
// para dar poder: ni suma ni acepta (equipos_agentes.go), y ni borra equipos ni los cuelga de otro.

// teamPerm es con qué se cambian los equipos.
func teamPerm(c Caller) authz.Action {
	if c.Actor.Token != nil {
		return authz.OrgTeams
	}
	return authz.OrgTeamsManage
}
