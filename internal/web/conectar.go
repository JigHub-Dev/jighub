package web

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/mcpsrv"
	"jighub/internal/store"
)

// «Conectar agente»: los datos para que un cliente MCP use jighub.

// ConnectVM es la pantalla de Ajustes → Conectar agente.
type ConnectVM struct {
	Page
	URL string
	// ClaudeToken, Codex y Cursor son la configuración lista para pegar, con el token en la variable JIGHUB_TOKEN.
	ClaudeToken, Codex, Cursor string
	// ClaudeOAuth autoriza desde el navegador; con el registro automático cerrado hace falta un client_id.
	ClaudeOAuth  string
	Registration bool
	// IssueImages: la herramienta de subir imágenes a un issue solo existe con JIGHUB_ISSUE_IMAGES.
	IssueImages bool
	// Sites: las del sitio web solo existen con JIGHUB_SITES_DOMAIN.
	Sites bool
	// Toolsets son los conjuntos de herramientas que se pueden pedir en la dirección (?toolsets=).
	Toolsets string
}

// callbackPort es el puerto de retorno que se propone para autorizar Claude Code con una aplicación registrada a mano.
const callbackPort = "8787"

func (s *Server) connectView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	url := strings.TrimRight(s.cfg.BaseURL, "/") + "/mcp"
	add := "claude mcp add --transport http jighub " + url
	vm := ConnectVM{
		Page:         s.pageFor(w, r, u, "Conectar agente", "ajustes", Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, Crumb{Label: "Conectar agente"}),
		URL:          url,
		ClaudeToken:  add + ` --header "Authorization: Bearer $JIGHUB_TOKEN"`,
		Codex:        "[mcp_servers.jighub]\nurl = \"" + url + "\"\nbearer_token_env_var = \"JIGHUB_TOKEN\"",
		Cursor:       "{\n  \"mcpServers\": {\n    \"jighub\": {\n      \"url\": \"" + url + "\",\n      \"headers\": { \"Authorization\": \"Bearer ${env:JIGHUB_TOKEN}\" }\n    }\n  }\n}",
		Registration: s.oauth.DynamicRegistrationOpen(r.Context()),
		IssueImages:  s.cfg.IssueImages,
		Sites:        s.sites != nil,
		Toolsets:     strings.Join(mcpsrv.ToolsetNames(), ", "),
	}
	vm.ClaudeOAuth = add
	if !vm.Registration {
		vm.ClaudeOAuth += " --client-id TU_CLIENT_ID --callback-port " + callbackPort
	}
	s.render(w, r, http.StatusOK, connectPage(vm))
}
