package web

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/mcpsrv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// «Conectar agente»: los datos para que un cliente MCP use jighub.

func (s *Server) connectView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	url := strings.TrimRight(s.cfg.BaseURL, "/") + "/mcp"
	add := "claude mcp add --transport http jighub " + url
	vm := vcuentas.ConnectVM{
		Page:         s.pageFor(w, r, u, "Conectar agente", "ajustes", vbase.Crumb{Label: "Ajustes", Href: "/ajustes/perfil"}, vbase.Crumb{Label: "Conectar agente"}),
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
		vm.ClaudeOAuth += " --client-id TU_CLIENT_ID --callback-port " + vcuentas.CallbackPort
	}
	s.render(w, r, http.StatusOK, vcuentas.ConnectPage(vm))
}
