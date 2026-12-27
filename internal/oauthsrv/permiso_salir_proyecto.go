package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.ProjectLeave se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectLeave)
	mcpOptional = append(mcpOptional, authz.ProjectLeave)
	scopeText[authz.ProjectLeave] = ScopeInfo{Text: textos.CuentasOauthPermisoSalirProyecto, Risk: true}
}
