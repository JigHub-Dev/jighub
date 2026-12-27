package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgWebhooks se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgWebhooks)
	scopeText[authz.OrgWebhooks] = ScopeInfo{Text: textos.CuentasOauthPermisoWebhooks, Risk: true}
}
