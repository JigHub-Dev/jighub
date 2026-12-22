package api

import (
	"net/http"
	"time"

	"jighub/internal/topesagente"
)

// Topes por agente (docs/diseno/TOPES-DE-AGENTES.md). Solo lectura y solo los propios: ponerlos pide authz.AgentManage, que
// ningún token lleva, así que se hace en la web.

type agentLimitsJSON struct {
	// PerHour y MaxFiles son los topes; 0 es «sin tope».
	PerHour  int `json:"per_hour"`
	MaxFiles int `json:"max_files"`
	LastHour int `json:"last_hour"`
	// Stopped dice que ahora no puede entrar cambios; Reason, por qué; Until, cuándo vuelve solo (falta si hay que reanudarlo).
	Stopped bool       `json:"stopped"`
	Reason  string     `json:"reason,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
}

// SetAgentLimits conecta el servicio de topes.
func (a *API) SetAgentLimits(s *topesagente.Service) { a.agentLimits = s }

func (a *API) registerAgentLimits() {
	a.handle("GET /api/v1/user/limits", a.need(a.ownAgentLimits))
}

func (a *API) ownAgentLimits(w http.ResponseWriter, r *http.Request, c caller) {
	out := agentLimitsJSON{}
	if a.agentLimits != nil && c.actor.Kind == "agent" {
		st, err := a.agentLimits.State(r.Context(), c.actor.ID, c.actor.Handle, a.agentLimits.Clock())
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los topes.")
			return
		}
		out = agentLimitsJSON{PerHour: st.PerHour, MaxFiles: st.MaxFiles, LastHour: st.LastHour, Stopped: st.Stopped(), Reason: st.Motivo()}
		if !st.Until.IsZero() {
			out.Until = &st.Until
		}
	}
	ok(w, out)
}
