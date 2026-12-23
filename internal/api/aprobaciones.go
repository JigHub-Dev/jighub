package api

import (
	"errors"
	"net/http"
	"strings"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// Aprobar y rechazar zonas. La regla (persona con project.approve que no sea autora ni responsable) está en internal/approvals, la
// misma que usa la web; un token de agente nunca decide.

type decisionJSON struct {
	// Trunk es el tronco donde esperaba; falta si es principal.
	Trunk     string  `json:"trunk,omitempty"`
	ID        string  `json:"id"`
	State     string  `json:"state"` // approved | landed | rejected | blocked
	DecidedBy string  `json:"decided_by"`
	Tx        *uint64 `json:"tx,omitempty"` // el @N si ya entró
	// Already: ya estaba decidida así; la petición no cambió nada.
	Already bool `json:"already"`
}

type rejectIn struct {
	Reason string `json:"reason"`
}

func (a *API) approvalApprove(w http.ResponseWriter, r *http.Request, c caller) {
	a.decide(w, r, c, true)
}

func (a *API) approvalReject(w http.ResponseWriter, r *http.Request, c caller) {
	a.decide(w, r, c, false)
}

func (a *API) decide(w http.ResponseWriter, r *http.Request, c caller, approve bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if approve && !a.canEnter(w, r, c, p) { // aprobar entra el cambio retenido
		return
	}
	var in rejectIn
	if !approve && !readJSON(w, r, &in) {
		return
	}
	svc := approvals.Service{Q: a.d.Q, Authz: a.d.Authz, JD: a.t.JD, OnDecided: a.t.OnApproval}
	if a.prop.Props != nil {
		svc.Gate = a.prop.Props.BeforeApproval
	}
	trunk := strings.TrimSpace(r.URL.Query().Get("trunk"))
	if trunk == jigd.Principal {
		trunk = ""
	}
	res, err := svc.Decide(jigd.WithTrunk(r.Context(), trunk), c.actor, p, r.PathValue("id"), approve, in.Reason, c.ip)
	var stale *approvals.StaleError
	switch {
	case err == nil:
		ok(w, decisionJSON{Trunk: trunk, ID: res.ID, State: res.State, DecidedBy: res.By, Tx: res.Tx, Already: res.Repeated})
	case errors.Is(err, approvals.ErrForbidden):
		a.deny(w, r, c, authz.ProjectApprove, "project", p.ID.String())
	case errors.Is(err, approvals.ErrOwnChange):
		fail(w, http.StatusForbidden, "own_change", err.Error())
	case errors.Is(err, approvals.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa aprobación.")
	case errors.Is(err, approvals.ErrDecided):
		failConflict(w, "already_decided", err)
	case errors.As(err, &stale), errors.Is(err, approvals.ErrBusy):
		failConflict(w, "conflict", err)
	case errors.Is(err, approvals.ErrTrunkClosed):
		failConflict(w, "conflict", err)
	case errors.Is(err, approvals.ErrReason):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		a.failJD(w, err)
	}
}
