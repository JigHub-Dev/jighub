package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.ProjectImage se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectImage)
	mcpOptional = append(mcpOptional, authz.ProjectImage)
	scopeText[authz.ProjectImage] = ScopeInfo{Text: textos.CuentasOauthPermisoImagen, Risk: true}
}
