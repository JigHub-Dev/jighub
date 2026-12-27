package oauthsrv

import (
	"jighub/internal/authz"
	"jighub/internal/textos"
)

// authz.ProjectSections se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.ProjectSections)
	scopeText[authz.ProjectSections] = ScopeInfo{Text: textos.CuentasOauthPermisoSecciones, Risk: true}
}
