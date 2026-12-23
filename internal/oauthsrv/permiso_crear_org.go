package oauthsrv

import "jighub/internal/authz"

// authz.OrgCreate se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgCreate)
	mcpOptional = append(mcpOptional, authz.OrgCreate)
	scopeText[authz.OrgCreate] = ScopeInfo{Label: "Crear organizaciones a tu nombre", Risk: true}
}
