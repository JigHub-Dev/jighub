package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// Los permisos del informe «Quién puede qué»: jh los puede pedir y un cliente MCP los lleva si la persona se los marca.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgAccessReport, authz.ProjectAccessReport)
	mcpOptional = append(mcpOptional, authz.OrgAccessReport, authz.ProjectAccessReport)
	scopeText[authz.OrgAccessReport] = ScopeInfo{Text: textos.CuentasOauthPermisoInformeOrg, Risk: true}
	scopeText[authz.ProjectAccessReport] = ScopeInfo{Text: textos.CuentasOauthPermisoInformeProyecto, Risk: true}
}
