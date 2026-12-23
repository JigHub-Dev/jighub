package oauthsrv

import "jighub/internal/authz"

// authz.ProjectSections se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectSections)
	scopeText[authz.ProjectSections] = ScopeInfo{Label: "Encender y apagar las secciones de tus proyectos", Risk: true}
}
