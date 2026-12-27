package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgFreeze se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgFreeze)
	scopeText[authz.OrgFreeze] = ScopeInfo{Text: textos.CuentasOauthPermisoCongelar, Risk: true}
}
