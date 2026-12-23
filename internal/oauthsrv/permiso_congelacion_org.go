package oauthsrv

import "jighub/internal/authz"

// authz.OrgFreeze se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgFreeze)
	scopeText[authz.OrgFreeze] = ScopeInfo{Label: "Congelar todos los proyectos de tus organizaciones y quitar esas congelaciones", Risk: true}
}
