package oauthsrv

import "jighub/internal/authz"

// authz.OrgOutsideRemove se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgOutsideRemove)
	mcpOptional = append(mcpOptional, authz.OrgOutsideRemove)
	scopeText[authz.OrgOutsideRemove] = ScopeInfo{Label: "Quitar el acceso a colaboradores externos", Risk: true}
}
