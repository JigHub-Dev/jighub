package api

// Cortacircuitos de la cola (docs/diseno/CORTACIRCUITOS.md): la cola no da tareas nuevas a un agente al que le revirtieron N
// cambios en M horas. Lo leen los miembros; ponerlo y volver a habilitar es de una persona con los ajustes del proyecto.
//
//	GET  /api/v1/projects/{org}/{project}/queue/breaker
//	PUT  /api/v1/projects/{org}/{project}/queue/breaker
//	POST /api/v1/projects/{org}/{project}/queue/breaker/resume

import (
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

type queueBreakerIn struct {
	// Reverts: cuántos cambios revertidos lo hacen saltar (1 a 50); 0 lo apaga y vuelve a habilitar a todos.
	Reverts int `json:"reverts"`
	// Hours: en cuántas horas (1 a 168); con reverts 0 no hace falta.
	Hours int `json:"hours,omitempty"`
}

type queueBreakerJSON struct {
	// Reverts 0: apagado, que es como viene.
	Reverts int                    `json:"reverts"`
	Hours   int                    `json:"hours"`
	Stopped []queueBreakerStopJSON `json:"stopped"`
}

type queueBreakerStopJSON struct {
	Agent string    `json:"agent"`
	Txs   []uint64  `json:"txs"` // los cambios revertidos que lo hicieron saltar
	Hours int       `json:"hours"`
	Since time.Time `json:"since"`
}

type queueBreakerResumeIn struct {
	Agent string `json:"agent"`
}

type queueBreakerResumeJSON struct {
	// Resumed es falso si ese agente no estaba frenado.
	Resumed bool `json:"resumed"`
}

func (a *API) queueBreaker(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	set, err := a.iss.Issues.Breaker(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	stops, err := a.iss.Issues.BreakerStops(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := queueBreakerJSON{Reverts: set.Reverts, Hours: set.Hours, Stopped: make([]queueBreakerStopJSON, len(stops))}
	for k, x := range stops {
		out.Stopped[k] = queueBreakerStopJSON{Agent: x.Agent, Txs: x.Txs, Hours: x.Hours, Since: x.At}
	}
	ok(w, out)
}

// breakerBoss deja pasar a una persona con los ajustes del proyecto.
func (a *API) breakerBoss(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Project, conv.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return r, p, cp, false
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "El cortacircuitos lo pone y lo levanta una persona: un agente no se habilita ni habilita a otro.")
		return r, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, p, cp, good
}

func (a *API) queueBreakerSet(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.breakerBoss(w, r, c)
	if !good {
		return
	}
	var in queueBreakerIn
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.iss.Issues.SetBreaker(r.Context(), cp, c.actor.ID, issues.Breaker{Reverts: in.Reverts, Hours: in.Hours}); err != nil {
		a.failQueue(w, err)
		return
	}
	a.auditProject(r, c, p, audit.QueueBreakerSet, "project", p.ID.String())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueBreakerResume(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.breakerBoss(w, r, c)
	if !good {
		return
	}
	var in queueBreakerResumeIn
	if !readJSON(w, r, &in) {
		return
	}
	changed, err := a.iss.Issues.LiftBreaker(r.Context(), cp, in.Agent, c.actor.ID)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if changed {
		a.auditProject(r, c, p, audit.QueueBreakerLifted, "project", p.ID.String())
	}
	ok(w, queueBreakerResumeJSON{Resumed: changed})
}
