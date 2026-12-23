package oauthsrv

import "jighub/internal/authz"

// El permiso de la revisión de accesos: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAccessReview)
	mcpOptional = append(mcpOptional, authz.OrgAccessReview)
	scopeText[authz.OrgAccessReview] = ScopeInfo{Label: "Retirar accesos sin usar de tus organizaciones", Risk: true}
}
