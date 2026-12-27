package api

// DELETE …/review-queue: quitarse de una revisión pedida que no toca. Lo que espera revisión sale en /api/v1/user/waiting.

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/porrevisar"
)

// reviewDecline es DELETE …/review-queue?proposal=N (o change=N): quien lleva el token se quita de una revisión que le pidieron y
// no le toca.
func (a *API) reviewDecline(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	number, _ := strconv.Atoi(r.URL.Query().Get("proposal"))
	change, _ := strconv.ParseUint(r.URL.Query().Get("change"), 10, 63)
	if (number > 0) == (change > 0) || number < 0 || a.t.Reviews == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Manda `proposal` o `change`, uno de los dos.")
		return
	}
	removed, err := porrevisar.Decline(ctx, a.d.Q, a.prop.Props, a.t.Reviews, p, cp, c.actor, c.convActor(), number, change)
	switch {
	case err != nil:
		a.failProp(w, err)
	case !removed:
		fail(w, http.StatusNotFound, "not_found", "No tenías una revisión pedida ahí.")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
