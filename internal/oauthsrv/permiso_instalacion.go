package oauthsrv

import "jighub/internal/authz"

// authz.InstanceManage se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.InstanceManage)
	mcpOptional = append(mcpOptional, authz.InstanceManage)
	scopeText[authz.InstanceManage] = ScopeInfo{Label: "Administrar la instalación (solo sirve a quien la administra)", Risk: true}
}
