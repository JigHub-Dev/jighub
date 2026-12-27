package web

// Pausar de una vez los agentes de la lista (internal/accounts/agentes_pausa_todos.go).

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/store"
	"jighub/internal/textos"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		for _, base := range []string{"/ajustes/agentes", "/orgs/{org}/agentes"} {
			g.HandleFunc("POST "+base+"/pausar-todos", s.acct(s.agentPauseAll))
		}
	})
}

func (s *Server) agentPauseAll(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	slug, back := r.PathValue("org"), "/ajustes/agentes"
	if slug != "" {
		back = "/orgs/" + slug + "/agentes"
	}
	if !s.formOrFail(w, r) {
		return
	}
	paused, err := s.accounts.PauseAgents(r.Context(), c, slug, formVal(r, "motivo"))
	msg := textos.EnjambreAgentesPausadosNinguno.T(r.Context())
	if n := len(paused); n > 0 {
		msg = textos.EnjambreAgentesPausados.T(r.Context(), n)
	}
	s.finish(w, r, back, err, msg+" "+textos.EnjambreAgentesPausaSeQuita.T(r.Context()))
}
