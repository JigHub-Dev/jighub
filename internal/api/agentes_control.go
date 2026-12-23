package api

// Frenar a un agente (internal/accounts/agentes_pausa.go). Lo pide el propio agente para sí, o la persona que responde por
// él con un token que lleve account.sessions. Quitar la pausa no está aquí: devuelve poder y se hace en la web.
//
//	POST /api/v1/agents/{handle}/pause
//	POST /api/v1/agents/{handle}/revoke-credentials

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (a *API) registerAgentControl() {
	a.handle("POST /api/v1/agents/{handle}/pause", a.need(a.agentPause))
	a.handle("POST /api/v1/agents/{handle}/revoke-credentials", a.need(a.agentRevokeCredentials))
}

type agentPauseIn struct {
	Reason string `json:"reason,omitempty"`
}

type agentPauseJSON struct {
	Handle   string    `json:"handle"`
	PausedAt time.Time `json:"paused_at"`
	Reason   string    `json:"reason,omitempty"`
}

// stoppableAgent resuelve el agente de la ruta para frenarlo: el propio agente, o quien puede frenarlo. Lo ajeno contesta
// igual que lo que no existe. Si no deja pasar, ya contestó.
// noSuchAgentFor es lo que oye quien nombra un agente que no puede frenar. A un agente le dice además lo que sí puede hacer, y el
// texto es el mismo exista el otro o no.
func noSuchAgentFor(c caller) string {
	if c.actor.Kind != "agent" {
		return accounts.NoSuchAgent
	}
	return "Un agente solo se pausa o se corta a sí mismo. Si otro va mal, díselo a quien responde por ti (ask_question en MCP, " +
		"«jh preguntar»), y mira qué está haciendo en el enjambre del proyecto (swarm_status, «jh enjambre»)."
}

func (a *API) stoppableAgent(w http.ResponseWriter, r *http.Request, c caller) (store.User, bool) {
	var none store.User
	if a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las cuentas no están disponibles en este servidor.")
		return none, false
	}
	handle := strings.TrimPrefix(r.PathValue("handle"), "@")
	self := c.actor.Kind == "agent" && strings.EqualFold(handle, c.actor.Handle)
	if !self && c.actor.IsHuman() && !a.d.Authz.Can(r.Context(), c.actor, authz.AccountSessions, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.AccountSessions, "user", c.actor.Handle)
		return none, false
	}
	agent, err := a.d.Q.GetUserByHandle(r.Context(), strings.ToLower(handle))
	if err == nil && !self {
		var may bool
		may, err = a.d.Accounts.MayStopAgent(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, agent)
		if err == nil && !may {
			fail(w, http.StatusNotFound, "not_found", noSuchAgentFor(c))
			return none, false
		}
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusNotFound, "not_found", noSuchAgentFor(c))
		} else {
			a.failAccounts(w, err)
		}
		return none, false
	}
	return agent, true
}

func (a *API) agentPause(w http.ResponseWriter, r *http.Request, c caller) {
	var in agentPauseIn
	if !readStrict(w, r, &in) {
		return
	}
	agent, good := a.stoppableAgent(w, r, c)
	if !good {
		return
	}
	if err := a.d.Accounts.PauseAgent(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, agent, in.Reason); err != nil {
		a.failAccounts(w, err)
		return
	}
	at := time.Now().UTC()
	// Quien responde se entera cuando el agente se frena solo; si lo frenó una persona, ya lo sabe.
	if c.actor.ID == agent.ID && a.agentLimits != nil {
		why := "Ya no puede nada hasta que quites la pausa en su página."
		if reason := strings.TrimSpace(in.Reason); reason != "" {
			why = "Motivo: " + reason + ". " + why
		}
		a.agentLimits.Tell(r.Context(), agent, agent.Handle+" se puso en pausa", why, "pausa:"+at.Format(time.RFC3339))
	}
	ok(w, agentPauseJSON{Handle: agent.Handle, PausedAt: at, Reason: strings.TrimSpace(in.Reason)})
}

type agentCutJSON struct {
	Handle         string `json:"handle"`
	Sessions       int64  `json:"sessions"`
	Tokens         int64  `json:"tokens"`
	Authorizations int64  `json:"authorizations"`
	Runners        int    `json:"runners"`
	CIPolicies     int64  `json:"ci_policies"`
}

// agentRevokeCredentials corta todas las credenciales del agente. Si la pide él, la de esta petición es la última que usa.
func (a *API) agentRevokeCredentials(w http.ResponseWriter, r *http.Request, c caller) {
	agent, good := a.stoppableAgent(w, r, c)
	if !good {
		return
	}
	cut, err := a.d.Accounts.CutAgentCredentials(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, agent)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, agentCutJSON{Handle: agent.Handle, Sessions: cut.Sessions, Tokens: cut.Tokens, Authorizations: cut.Grants,
		Runners: len(cut.Runners), CIPolicies: cut.CIPolicies})
}
