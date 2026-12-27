package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgDefaults se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgDefaults)
	scopeText[authz.OrgDefaults] = ScopeInfo{Text: textos.CuentasOauthPermisoAjustesOrg, Risk: true}
}
