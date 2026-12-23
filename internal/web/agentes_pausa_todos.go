package web

// Pausar de una vez los agentes de la lista (internal/accounts/agentes_pausa_todos.go).

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/store"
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
	msg := "Ningún agente nuevo en pausa."
	if n := len(paused); n == 1 {
		msg = "Un agente en pausa."
	} else if n > 1 {
		msg = strconv.Itoa(n) + " agentes en pausa."
	}
	s.finish(w, r, back, err, msg+" La pausa se quita en la página de cada uno.")
}

// anyManaged dice si en la lista hay algún agente que quien mira gestiona y que siga activo.
func anyManaged(rows []AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid {
			return true
		}
	}
	return false
}

// anyStoppable dice si en la lista hay algún agente que quien mira gestiona y que todavía no esté frenado.
func anyStoppable(rows []AgentRow) bool {
	for _, a := range rows {
		if a.Href != "" && !a.User.DisabledAt.Valid && !a.User.PausedAt.Valid {
			return true
		}
	}
	return false
}
