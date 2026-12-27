package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.OrgProfile se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgProfile)
	mcpOptional = append(mcpOptional, authz.OrgProfile)
	scopeText[authz.OrgProfile] = ScopeInfo{Text: textos.CuentasOauthPermisoPaginaOrg, Risk: true}
}
