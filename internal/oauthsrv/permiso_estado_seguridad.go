package oauthsrv

import "jighub/internal/authz"

// authz.OrgSecurityRead: jh lo puede pedir y un cliente MCP lo lleva si la persona se lo marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgSecurityRead)
	mcpOptional = append(mcpOptional, authz.OrgSecurityRead)
	scopeText[authz.OrgSecurityRead] = ScopeInfo{Label: "Ver el estado de seguridad de tus organizaciones: quién no tiene dos pasos, accesos amplios, el estado del SSO y SCIM y agentes sin responsable", Risk: true}
}
