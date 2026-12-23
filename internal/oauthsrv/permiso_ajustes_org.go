package oauthsrv

import "jighub/internal/authz"

// authz.OrgDefaults se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgDefaults)
	scopeText[authz.OrgDefaults] = ScopeInfo{Label: "Cambiar lo que tus organizaciones ponen a sus proyectos (ajustes de los nuevos, referencias, plantillas de respuesta, discusiones y primeras contribuciones)", Risk: true}
}
