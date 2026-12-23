package oauthsrv

import "jighub/internal/authz"

// authz.OrgAudit: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAudit)
	mcpOptional = append(mcpOptional, authz.OrgAudit)
	scopeText[authz.OrgAudit] = ScopeInfo{Label: "Leer y exportar la auditoría de tus organizaciones", Risk: true}
}
