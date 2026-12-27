package web

// Pausa de un agente en la web (internal/accounts/agentes_pausa.go): se pone y se quita desde su página.

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditText(audit.AgentPaused, textos.CuentasRegistroAudAgentPaused)
	vbase.AuditText(audit.AgentUnpaused, textos.CuentasRegistroAudAgentUnpaused)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("POST "+base+"/pausa", s.acct(s.agentPause))
		}
	})
}

func (s *Server) agentPause(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if formVal(r, "estado") == "quitar" {
		s.finish(w, r, base, s.accounts.UnpauseAgent(r.Context(), c, a), textos.RevisionAgentesPausaQuitada.T(r.Context()))
		return
	}
	s.finish(w, r, base, s.accounts.PauseAgent(r.Context(), c, a, formVal(r, "motivo")), textos.RevisionAgentesPausaPuesta.T(r.Context()))
}
