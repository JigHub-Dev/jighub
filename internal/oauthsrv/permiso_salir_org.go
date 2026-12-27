package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgLeave se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgLeave)
	mcpOptional = append(mcpOptional, authz.OrgLeave)
	scopeText[authz.OrgLeave] = ScopeInfo{Text: textos.CuentasOauthPermisoSalirOrg, Risk: true}
}
