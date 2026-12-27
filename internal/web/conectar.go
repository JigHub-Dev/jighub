package web

import (
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/mcpsrv"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// «Conectar agente»: los datos para que un cliente MCP use jighub.

func (s *Server) connectView(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	signup := "/ajustes/agentes"
	if p := r.URL.Query().Get("proyecto"); p != "" { // solo va en el enlace: el alta comprueba qué es y si se puede
		signup += "?proyecto=" + url.QueryEscape(p)
	}
	mcpURL := strings.TrimRight(s.cfg.BaseURL, "/") + "/mcp"
	add := "claude mcp add --transport http jighub " + mcpURL
	ctx := r.Context()
	title := textos.CuentasDatosConectarAgente.T(ctx)
	vm := vcuentas.ConnectVM{
		Page:         s.pageFor(w, r, u, title, "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx), Href: "/ajustes/perfil"}, vbase.Crumb{Label: title}),
		URL:          mcpURL,
		SignupHref:   signup + "#ag-nuevo",
		ClaudeToken:  add + ` --header "Authorization: Bearer $JIGHUB_TOKEN"`,
		Codex:        "[mcp_servers.jighub]\nurl = \"" + mcpURL + "\"\nbearer_token_env_var = \"JIGHUB_TOKEN\"",
		Cursor:       "{\n  \"mcpServers\": {\n    \"jighub\": {\n      \"url\": \"" + mcpURL + "\",\n      \"headers\": { \"Authorization\": \"Bearer ${env:JIGHUB_TOKEN}\" }\n    }\n  }\n}",
		Registration: s.oauth.DynamicRegistrationOpen(r.Context()),
		IssueImages:  s.cfg.IssueImages,
		Sites:        s.sites != nil,
		Toolsets:     strings.Join(mcpsrv.ToolsetNames(), ", "),
	}
	vm.ClaudeOAuth = add
	scopes := make([]string, len(oauthsrv.MCPScopes))
	for i, a := range oauthsrv.MCPScopes {
		scopes[i] = string(a)
	}
	vm.OAuthScopes = strings.Join(scopes, " ")
	if !vm.Registration {
		vm.ClaudeOAuth += " --client-id " + textos.CuentasDatosTuClientID.T(ctx) + " --callback-port " + vcuentas.CallbackPort
	}
	s.render(w, r, http.StatusOK, vcuentas.ConnectPage(vm))
}
