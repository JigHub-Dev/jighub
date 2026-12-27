package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.ProjectTrunks se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectTrunks)
	mcpOptional = append(mcpOptional, authz.ProjectTrunks)
	scopeText[authz.ProjectTrunks] = ScopeInfo{Text: textos.CuentasOauthPermisoTroncos, Risk: true}
}
