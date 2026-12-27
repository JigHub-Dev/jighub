package web

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/mcpsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// «Conectar agente»: los datos para que un cliente MCP use jighub.

func (s *Server) connectView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	url := strings.TrimRight(s.cfg.BaseURL, "/") + "/mcp"
	add := "claude mcp add --transport http jighub " + url
	ctx := r.Context()
	title := textos.CuentasDatosConectarAgente.T(ctx)
	vm := vcuentas.ConnectVM{
		Page:         s.pageFor(w, r, u, title, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: title}),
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
		vm.ClaudeOAuth += " --client-id " + textos.CuentasDatosTuClientID.T(ctx) + " --callback-port " + vcuentas.CallbackPort
	}
	s.render(w, r, http.StatusOK, vcuentas.ConnectPage(vm))
}
