package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// ConnectVM es la pantalla de Ajustes → Conectar agente.
type ConnectVM struct {
	vbase.Page
	URL string
	// SignupHref es el alta de un agente, con el proyecto del que se llegó si lo hay.
	SignupHref string
	// ClaudeToken, Codex y Cursor son la configuración lista para pegar, con el token en la variable JIGHUB_TOKEN.
	ClaudeToken, Codex, Cursor string
	// ClaudeOAuth autoriza desde el navegador; con el registro automático cerrado hace falta un client_id.
	ClaudeOAuth  string
	Registration bool
	// OAuthScopes son los permisos que pide un cliente MCP: la aplicación registrada a mano tiene que llevarlos todos.
	OAuthScopes string
	// IssueImages: la herramienta de subir imágenes a un issue solo existe con JIGHUB_ISSUE_IMAGES.
	IssueImages bool
	// Sites: las del sitio web solo existen con JIGHUB_SITES_DOMAIN.
	Sites bool
	// Toolsets son los conjuntos de herramientas que se pueden pedir en la dirección (?toolsets=).
	Toolsets string
}

// callbackPort es el puerto de retorno que se propone para autorizar Claude Code con una aplicación registrada a mano.
const CallbackPort = "8787"
