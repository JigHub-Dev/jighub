package api

// Parar el enjambre (docs/diseno/PARAR-EL-ENJAMBRE.md): se pide aquí con un token de persona; reanudar solo está en la web.
//
//	POST /api/v1/projects/{org}/{project}/swarm/halt
//	POST /api/v1/user/agents/halt
//	POST /api/v1/agents/{handle}/halt

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/parada"
	"jighub/internal/store"
)

const agentsHaltRoute = agentsRoute + "/halt"

func (a *API) registerHalt() {
	a.handle("POST "+projectGroup+"/swarm/halt", a.need(a.swarmHalt))
	a.handle("POST "+agentsHaltRoute, a.need(a.agentHaltAll))
	a.handle("POST /api/v1/agents/{handle}/halt", a.need(a.agentHalt))
}

type haltIn struct {
	Reason string `json:"reason,omitempty"`
}

type swarmHaltJSON struct {
	Project string `json:"project"`
	Halted  bool   `json:"halted"`
	Reason  string `json:"reason,omitempty"`
}

type agentHaltAllJSON struct {
	Halted []string `json:"halted"`
}

type agentHaltJSON struct {
	Handle string `json:"handle"`
	Halted bool   `json:"halted"`
	Reason string `json:"reason,omitempty"`
}

// failHalted contesta si err es un rechazo por estar parado, y dice si lo era.
func failHalted(w http.ResponseWriter, err error) bool {
	var stopped *parada.Stopped
	if !errors.As(err, &stopped) {
		return false
	}
	fail(w, http.StatusForbidden, parada.Code, stopped.Reason)
	return true
}

// halted corta a un agente parado en lo que manda hacer sin pasar por la puerta de entrada ni por la cola (desplegar). Con
// verdadero ya contestó.
func (a *API) halted(w http.ResponseWriter, r *http.Request, c caller, p store.Project) bool {
	if c.actor.Kind != "agent" {
		return false
	}
	err := parada.Check(r.Context(), a.d.Q, p.ID, &c.actor.ID)
	switch {
	case err == nil:
		return false
	case failHalted(w, err):
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar si estás parado.")
	}
	return true
}

func (a *API) swarmHalt(w http.ResponseWriter, r *http.Request, c caller) {
	var in haltIn
	if !readStrict(w, r, &in) {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las cuentas no están disponibles en este servidor.")
		return
	}
	if c.actor.IsHuman() && !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	name := org.Slug + "/" + p.Slug
	if err := a.d.Accounts.HaltProject(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p, name, in.Reason); err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, swarmHaltJSON{Project: name, Halted: true, Reason: in.Reason})
}

// agentHalt para a un solo agente. Las mismas reglas que al contenerlo en la web (accounts.HaltAgent): una persona que pueda
// frenarlo, también con un token; un agente no, ni a sí mismo (para eso tiene la pausa).
func (a *API) agentHalt(w http.ResponseWriter, r *http.Request, c caller) {
	var in haltIn
	if !readStrict(w, r, &in) {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Los agentes los para una persona.")
		return
	}
	agent, good := a.stoppableAgent(w, r, c)
	if !good {
		return
	}
	already, err := a.d.Accounts.HaltAgent(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, agent, in.Reason)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	if already {
		fail(w, http.StatusConflict, "conflict", "@"+agent.Handle+" ya está parado.")
		return
	}
	ok(w, agentHaltJSON{Handle: agent.Handle, Halted: true, Reason: strings.TrimSpace(in.Reason)})
}

func (a *API) agentHaltAll(w http.ResponseWriter, r *http.Request, c caller) {
	var in haltIn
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
	halted, err := a.d.Accounts.HaltAgents(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, in.Reason)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, agentHaltAllJSON{Halted: halted})
}
