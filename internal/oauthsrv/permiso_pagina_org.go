package oauthsrv

import "jighub/internal/authz"

// authz.OrgProfile se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgProfile)
	mcpOptional = append(mcpOptional, authz.OrgProfile)
	scopeText[authz.OrgProfile] = ScopeInfo{Label: "Cambiar el nombre visible, la imagen y la página de tus organizaciones", Risk: true}
}
