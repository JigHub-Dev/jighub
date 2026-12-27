package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// El permiso de la revisión de accesos: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAccessReview)
	mcpOptional = append(mcpOptional, authz.OrgAccessReview)
	scopeText[authz.OrgAccessReview] = ScopeInfo{Text: textos.CuentasOauthPermisoRevisarAccesos, Risk: true}
}
