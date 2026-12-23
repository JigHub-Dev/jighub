package api

// Pausar el reparto de la cola (docs/diseno/COLA-DE-AGENTES.md, «Pausar el reparto»): nadie toma más y lo tomado se termina.
// Como poner y sacar, lo decide una persona con `project.land`; si está pausado se lee en GET …/queue/limits.
//
//	POST   /api/v1/projects/{org}/{project}/queue/pause   {"reason", "plan"}
//	DELETE /api/v1/projects/{org}/{project}/queue/pause   ?plan=N
//
// Con `plan` (el número de un issue) se pausa solo ese issue y lo que cuelga de él; el resto de la cola sigue
// (docs/diseno/COLA-DE-AGENTES.md, «Pausar un plan»). Los planes pausados se leen en GET …/queue/limits.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/issues"
)

type queuePauseIn struct {
	// Reason: por qué, para quien pida trabajo; hasta 200 caracteres.
	Reason string `json:"reason,omitempty"`
	// Plan: pausa solo el issue con este número y lo que cuelga de él.
	Plan int `json:"plan,omitempty"`
}

type planPauseJSON struct {
	Number int       `json:"number"` // el issue del que cuelga el plan
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

func planPauseView(p issues.PlanPause) planPauseJSON {
	return planPauseJSON{Number: p.Number, At: p.At, By: p.By, Reason: p.Reason}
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
	if in.Plan < 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`plan` es el número de un issue.")
		return
	}
	action := audit.QueuePaused
	var changed bool
	var err error
	if in.Plan > 0 {
		action = audit.PlanPaused
		changed, err = a.iss.Issues.PausePlan(r.Context(), cp, in.Plan, c.actor.ID, in.Reason)
	} else {
		changed, err = a.iss.Issues.PauseQueue(r.Context(), cp, c.actor.ID, in.Reason)
	}
	if err != nil {
		a.failPlanPause(w, err)
		return
	}
	if changed {
		a.auditProject(r, c, p, action, "project", p.ID.String())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) queueResume(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.queueBoss(w, r, c)
	if !good {
		return
	}
	action := audit.QueueResumed
	var changed bool
	var err error
	if v := r.URL.Query().Get("plan"); v != "" {
		n, bad := strconv.Atoi(v)
		if bad != nil || n < 1 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "`plan` es el número de un issue.")
			return
		}
		action = audit.PlanResumed
		changed, err = a.iss.Issues.ResumePlan(r.Context(), cp, n)
	} else {
		changed, err = a.iss.Issues.ResumeQueue(r.Context(), cp)
	}
	if err != nil {
		a.failPlanPause(w, err)
		return
	}
	if changed {
		a.auditProject(r, c, p, action, "project", p.ID.String())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) failPlanPause(w http.ResponseWriter, err error) {
	var covered *issues.PlanCovered
	switch {
	case errors.As(err, &covered):
		fail(w, http.StatusConflict, "plan_paused_above", "No tiene pausa propia: "+covered.Error()+".")
	case errors.Is(err, issues.ErrNotFound), errors.Is(err, issues.ErrState):
		a.failIssue(w, err)
	default:
		a.failQueue(w, err)
	}
}
