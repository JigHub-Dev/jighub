package api

// Ordenar varios issues de la cola de una vez (docs/diseno/COLA-DE-AGENTES.md, «Orden a mano»). Como mover uno, lo decide una
// persona con `project.land`.
//
//	POST /api/v1/projects/{org}/{project}/queue/order  {"numbers": [12, 7], "plan": 0, "priority": "alta"}

import (
	"errors"
	"net/http"

	"jighub/internal/issues"
)

type queueOrderIn struct {
	// Numbers: de 1 a 100 issues de la cola, en el orden en que quieres que salgan. O plan, no los dos.
	Numbers []int `json:"numbers,omitempty"`
	// Plan: el número de un issue; pone delante todo lo suyo que esté en la cola, en el orden en que ya está.
	Plan int `json:"plan,omitempty"`
	// Priority: alta, normal o baja, para todos ellos; sin decirla, cada uno conserva la suya.
	Priority string `json:"priority,omitempty"`
}

type queueOrderOut struct {
	Done      []int `json:"done"`
	NotQueued []int `json:"not_queued"`
	// Mixed: eran de varias prioridades; salen por prioridad y el orden dado vale dentro de cada una.
	Mixed bool `json:"mixed,omitempty"`
}

func (a *API) queueOrder(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, cp, good := a.queueBoss(w, r, c)
	if !good {
		return
	}
	var in queueOrderIn
	if !readJSON(w, r, &in) {
		return
	}
	var priority *int
	if in.Priority != "" {
		n, err := issues.ParsePriority(in.Priority)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		priority = &n
	}
	got, err := a.iss.Issues.OrderQueued(r.Context(), cp, in.Numbers, in.Plan, priority)
	switch {
	case errors.Is(err, issues.ErrQueueOrder):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	case errors.Is(err, issues.ErrNotFound):
		a.failIssue(w, err)
		return
	case err != nil:
		a.failQueue(w, err)
		return
	}
	ok(w, queueOrderOut{Done: append([]int{}, got.Done...), NotQueued: append([]int{}, got.NotQueued...), Mixed: got.Mixed})
}
