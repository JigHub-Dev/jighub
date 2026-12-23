package oauthsrv

import "jighub/internal/authz"

// authz.ProjectImage se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectImage)
	mcpOptional = append(mcpOptional, authz.ProjectImage)
	scopeText[authz.ProjectImage] = ScopeInfo{Label: "Poner o quitar la imagen de tus proyectos", Risk: true}
}
