package api

// Pausar el reparto de la cola (docs/diseno/COLA-DE-AGENTES.md, «Pausar el reparto»): nadie toma más y lo tomado se termina.
// Como poner y sacar, lo decide una persona con `project.land`; si está pausado se lee en GET …/queue/limits.
//
//	POST   /api/v1/projects/{org}/{project}/queue/pause
//	DELETE /api/v1/projects/{org}/{project}/queue/pause

import (
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/issues"
)

type queuePauseIn struct {
	// Reason: por qué, para quien pida trabajo; hasta 200 caracteres.
	Reason string `json:"reason,omitempty"`
}

type queuePauseJSON struct {
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

func queuePauseView(p issues.QueuePause) *queuePauseJSON {
	if !p.On() {
		return nil
	}
	return &queuePauseJSON{At: p.At, By: p.By, Reason: p.Reason}
}

func (a *API) queuePause(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.queueBoss(w, r, c)
	if !good {
		return
	}
	var in queuePauseIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // el motivo es opcional
		return
	}
	changed, err := a.iss.Issues.PauseQueue(r.Context(), cp, c.actor.ID, in.Reason)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if changed {
		a.auditProject(r, c, p, audit.QueuePaused, "project", p.ID.String())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueResume(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.queueBoss(w, r, c)
	if !good {
		return
	}
	changed, err := a.iss.Issues.ResumeQueue(r.Context(), cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	if changed {
		a.auditProject(r, c, p, audit.QueueResumed, "project", p.ID.String())
	}
	w.WriteHeader(http.StatusNoContent)
}
