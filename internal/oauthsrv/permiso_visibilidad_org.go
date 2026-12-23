package oauthsrv

import "jighub/internal/authz"

// authz.OrgVisibility se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgVisibility)
	mcpOptional = append(mcpOptional, authz.OrgVisibility)
	scopeText[authz.OrgVisibility] = ScopeInfo{Label: "Hacer públicas o privadas tus organizaciones", Risk: true}
}
