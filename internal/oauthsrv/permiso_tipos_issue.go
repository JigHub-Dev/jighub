package oauthsrv

import "jighub/internal/authz"

// authz.OrgIssueTypes se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgIssueTypes)
	mcpOptional = append(mcpOptional, authz.OrgIssueTypes)
	scopeText[authz.OrgIssueTypes] = ScopeInfo{Label: "Definir los tipos de issue de tus organizaciones", Risk: true}
}
