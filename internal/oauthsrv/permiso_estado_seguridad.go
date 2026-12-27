package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgSecurityRead: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgSecurityRead)
	mcpOptional = append(mcpOptional, authz.OrgSecurityRead)
	scopeText[authz.OrgSecurityRead] = ScopeInfo{Text: textos.CuentasOauthPermisoSeguridad, Risk: true}
}
