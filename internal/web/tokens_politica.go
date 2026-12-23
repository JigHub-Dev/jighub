package web

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Tokens de agente que no cumplen SSO o dos pasos: la sección de la pestaña Seguridad de la organización y sus botones
// (internal/tokens/politica_org.go). Solo dueños, con confirmación reciente.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST /orgs/{org}/seguridad/tokens-agente/{id}/quitar", s.acct(s.orgAgentTokenCut))
		g.HandleFunc("POST /orgs/{org}/seguridad/tokens-agente/quitar-todos", s.acct(s.orgAgentTokensCutAll))
	})
	vbase.AuditLabels[audit.TokenOrgCut] = "Quitó a un token o una sesión el acceso a la organización"
}

func agentTokensAnchor(org store.Organization) string {
	return "/orgs/" + org.Slug + "/seguridad#tokens-agente"
}

func (s *Server) orgAgentTokenCut(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || id == uuid.Nil { // uuid.Nil sería «todos»
		s.notFound(w, r)
		return
	}
	_, err = s.tokens.CutFromOrg(r.Context(), c, org, id)
	s.finish(w, r, agentTokensAnchor(org), err, "Ese acceso ya no entra en "+org.Name+". En las demás organizaciones sigue igual.")
}

func (s *Server) orgAgentTokensCutAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgSecurity(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	n, err := s.tokens.CutFromOrg(r.Context(), c, org, uuid.Nil)
	msg := "No quedaba ningún token por cortar."
	if n > 0 {
		msg = vbase.Plural(n, "token de agente ya no entra", "tokens de agente ya no entran") + " en " + org.Name + "."
	}
	s.finish(w, r, agentTokensAnchor(org), err, msg)
}

// trasEncender lleva a la lista a quien acaba de encender una política que deja fuera accesos de agente ya abiertos, y se lo
// dice en el aviso. Si no se puede mirar, la política queda encendida igual y la lista se ve al abrir Seguridad.
func (s *Server) trasEncender(r *http.Request, c accounts.Caller, org store.Organization, back, msg string) (string, string) {
	list, err := s.tokens.OrgNonCompliant(r.Context(), c, org)
	if err != nil {
		slog.Error("seguridad: no se pudieron listar los accesos de agente que no cumplen", "org", org.Slug, "error", err)
		return back, msg
	}
	if len(list) == 0 {
		return back, msg
	}
	return agentTokensAnchor(org), msg + " " + vbase.Plural(len(list), "acceso de agente anterior ya no entra", "accesos de agente anteriores ya no entran") + ": míralos en Seguridad."
}
