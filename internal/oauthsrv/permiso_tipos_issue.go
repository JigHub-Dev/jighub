package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgIssueTypes se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgIssueTypes)
	mcpOptional = append(mcpOptional, authz.OrgIssueTypes)
	scopeText[authz.OrgIssueTypes] = ScopeInfo{Text: textos.CuentasOauthPermisoTiposIssue, Risk: true}
}
