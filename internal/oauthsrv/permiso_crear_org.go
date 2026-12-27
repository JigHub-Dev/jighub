package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgCreate se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgCreate)
	mcpOptional = append(mcpOptional, authz.OrgCreate)
	scopeText[authz.OrgCreate] = ScopeInfo{Text: textos.CuentasOauthPermisoCrearOrg, Risk: true}
}
