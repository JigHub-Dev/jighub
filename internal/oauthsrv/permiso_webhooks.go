package oauthsrv

import "jighub/internal/authz"

// authz.OrgWebhooks se ofrece al aprobar `jh`, siempre sin marcar; a los clientes MCP que autoriza una persona, no.
func init() {
	TerminalPermissions = append(TerminalPermissions, authz.OrgWebhooks)
	scopeText[authz.OrgWebhooks] = ScopeInfo{Label: "Manejar los webhooks de tus organizaciones (reciben lo de todos sus proyectos, también los privados)", Risk: true}
}
