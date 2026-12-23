package oauthsrv

import "jighub/internal/authz"

// Los permisos del informe «Quién puede qué»: jh los puede pedir y un cliente MCP los lleva si la persona se los marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAccessReport, authz.ProjectAccessReport)
	mcpOptional = append(mcpOptional, authz.OrgAccessReport, authz.ProjectAccessReport)
	scopeText[authz.OrgAccessReport] = ScopeInfo{Label: "Ver quién puede qué en tus organizaciones", Risk: true}
	scopeText[authz.ProjectAccessReport] = ScopeInfo{Label: "Ver quién puede qué en tus proyectos", Risk: true}
}
