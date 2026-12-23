package oauthsrv

import "jighub/internal/authz"

// authz.ProjectTrunks se ofrece al aprobar `jh` y al autorizar un cliente MCP, siempre sin marcar.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectTrunks)
	mcpOptional = append(mcpOptional, authz.ProjectTrunks)
	scopeText[authz.ProjectTrunks] = ScopeInfo{Label: "Crear, cerrar y ajustar troncos en tus proyectos", Risk: true}
}
