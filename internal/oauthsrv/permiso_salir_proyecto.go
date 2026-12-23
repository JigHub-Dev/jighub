package oauthsrv

import "jighub/internal/authz"

// authz.ProjectLeave se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectLeave)
	mcpOptional = append(mcpOptional, authz.ProjectLeave)
	scopeText[authz.ProjectLeave] = ScopeInfo{Label: "Sacarte de un proyecto en el que tienes un acceso a tu nombre", Risk: true}
}
