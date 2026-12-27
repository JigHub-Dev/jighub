package web

// Cortar todas las credenciales de un agente desde su página (internal/accounts/agentes_cortar.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	vbase.AuditLabels[audit.AgentCredentialsCut] = "Cortó todas las credenciales de un agente" // idioma: no (AuditLabels es de otra zona; traducción en textos)
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes/{handle}", "/orgs/{org}/agentes/{handle}"} {
			g.HandleFunc("POST "+base+"/cortar", s.acct(s.agentCut))
		}
	})
}

func (s *Server) agentCut(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	a, base, ok := s.loadAgent(w, r, c)
	if !ok {
		return
	}
	_, err := s.accounts.CutAgentCredentials(r.Context(), c, a)
	s.finish(w, r, base, err, textos.EnjambreAgentesCortadas.T(r.Context()))
}
