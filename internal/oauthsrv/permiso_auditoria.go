package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgAudit: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAudit)
	mcpOptional = append(mcpOptional, authz.OrgAudit)
	scopeText[authz.OrgAudit] = ScopeInfo{Text: textos.CuentasOauthPermisoAuditoria, Risk: true}
}
