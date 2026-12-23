package api

// Pausar de una vez los agentes a cargo (internal/accounts/agentes_pausa_todos.go).
//
//	POST /api/v1/user/agents/pause

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const agentsPauseRoute = agentsRoute + "/pause"

func (a *API) registerAgentPauseAll() {
	a.handle("POST "+agentsPauseRoute, a.need(a.agentPauseAll))
}

type agentPauseAllIn struct {
	Org    string `json:"org,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type agentPauseAllJSON struct {
	Paused []string `json:"paused"`
}

func (a *API) agentPauseAll(w http.ResponseWriter, r *http.Request, c caller) {
	var in agentPauseAllIn
	if !readStrict(w, r, &in) {
		return
	}
	if a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las cuentas no están disponibles en este servidor.")
		return
	}
	if c.actor.IsHuman() && !a.d.Authz.Can(r.Context(), c.actor, authz.AccountSessions, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.AccountSessions, "user", c.actor.Handle)
		return
	}
	paused, err := a.d.Accounts.PauseAgents(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, strings.TrimSpace(in.Org), in.Reason)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, agentPauseAllJSON{Paused: paused})
}
