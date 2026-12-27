package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgVisibility se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgVisibility)
	mcpOptional = append(mcpOptional, authz.OrgVisibility)
	scopeText[authz.OrgVisibility] = ScopeInfo{Text: textos.CuentasOauthPermisoVisibilidadOrg, Risk: true}
}
