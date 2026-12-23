package api

// Lo que un agente necesita para llevar hitos y etiquetas: ordenar las issues de un hito y la auditoría de cada cambio.

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/issues"
	"jighub/internal/store"
)

type milestoneMoveIn struct {
	Move string `json:"move"` // up | down | first | last
}

type milestonePositionJSON struct {
	Number   int `json:"number"`
	Position int `json:"position"` // desde 1, entre las abiertas del hito
}

var milestoneMoves = map[string]string{"up": issues.MoveUp, "down": issues.MoveDown, "first": issues.MoveFirst, "last": issues.MoveLast}

// milestoneMove cambia el puesto de una issue abierta dentro de su hito: el mismo orden y el mismo permiso que en la web.
func (a *API) milestoneMove(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
		return
	}
	number, err := strconv.ParseUint(r.PathValue("number"), 10, 31)
	if err != nil || number == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
		return
	}
	var in milestoneMoveIn
	if !readJSON(w, r, &in) {
		return
	}
	move, known := milestoneMoves[in.Move]
	if !known {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "move es up, down, first o last.",
			campoerr.Dato{Field: "move", Allowed: []string{"up", "down", "first", "last"}})
		return
	}
	pos, err := a.iss.Issues.MoveInMilestone(r.Context(), cp, id, int(number), move)
	switch {
	case errors.Is(err, issues.ErrMilestone):
		fail(w, http.StatusNotFound, "not_found", "No existe ese hito.")
		return
	case errors.Is(err, issues.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "Ese issue no está abierto en este hito.")
		return
	case errors.Is(err, issues.ErrMilestoneOrderMax):
		failCapped(w, http.StatusUnprocessableEntity, "invalid", err)
		return
	case err != nil:
		a.failIssue(w, err)
		return
	}
	a.auditProject(r, c, p, audit.MilestoneReordered, "milestone", id.String())
	ok(w, milestonePositionJSON{Number: int(number), Position: pos + 1})
}

// auditProject anota un cambio en un hito o una etiqueta de p con quien lo hizo.
func (a *API) auditProject(r *http.Request, c caller, p store.Project, action, kind, id string) {
	a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: kind, ResourceID: p.Slug + ":" + id, IP: c.ip}.By(c.actor))
}
