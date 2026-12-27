package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgOutsideRemove se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgOutsideRemove)
	mcpOptional = append(mcpOptional, authz.OrgOutsideRemove)
	scopeText[authz.OrgOutsideRemove] = ScopeInfo{Text: textos.CuentasOauthPermisoExternos, Risk: true}
}
