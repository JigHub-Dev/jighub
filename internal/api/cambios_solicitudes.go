package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Pedir revisión de un cambio @N, como en la web (internal/web/solicitudes.go): pedir y retirar, con project.land; las que
// esperan las ve quien lee el proyecto. Que un agente solo retire las que hizo él o le hicieron lo aplica review.Withdraw.

type changeReviewRequestJSON struct {
	ID          string    `json:"id"`
	Reviewer    string    `json:"reviewer"`
	Kind        string    `json:"kind"`
	RequestedBy string    `json:"requested_by"`
	Note        string    `json:"note"`
	RequestedAt time.Time `json:"requested_at"`
}

type changeReviewRequestsJSON struct {
	Requests []changeReviewRequestJSON `json:"review_requests"`
}

type changeReviewRequestIn struct {
	Reviewer string `json:"reviewer"`
	Note     string `json:"note,omitempty"`
	// One, con un equipo («organización/equipo»): pedirlo a una sola de sus personas.
	One bool `json:"one,omitempty"`
}

func (a *API) failReviewRequest(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, review.ErrNotYourRequest):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, review.ErrNoRequest):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, review.ErrNoReviewer), errors.Is(err, review.ErrSelf), errors.Is(err, review.ErrNoteLong), errors.Is(err, review.ErrPartyReviewer), errors.Is(err, review.ErrNoTeam), errors.Is(err, review.ErrNoneInTeam):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		a.failReview(w, err)
	}
}

// writeChangeRequests contesta las solicitudes que esperan en ese cambio.
func (a *API) writeChangeRequests(w http.ResponseWriter, r *http.Request, cp conv.Project, tx uint64, status int) {
	all, err := a.t.Reviews.Requests(r.Context(), cp, tx)
	if err != nil {
		a.failReviewRequest(w, err)
		return
	}
	out := changeReviewRequestsJSON{Requests: []changeReviewRequestJSON{}}
	for _, q := range all {
		if q.Pending() {
			out.Requests = append(out.Requests, changeReviewRequestJSON{ID: q.ID.String(), Reviewer: q.Name, Kind: q.Kind, RequestedBy: q.By, Note: q.Note, RequestedAt: q.At})
		}
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) changeReviewRequests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	a.writeChangeRequests(w, r, cp, tx, http.StatusOK)
}

func (a *API) changeReviewRequest(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	var in changeReviewRequestIn
	if !readJSON(w, r, &in) {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	if strings.TrimSpace(in.Reviewer) == "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Di a quién en `reviewer`: una persona, un agente o un equipo (organización/equipo).",
			campoerr.Dato{Field: "reviewer", Expected: "un nombre"})
		return
	}
	var created bool
	var err error
	switch {
	case strings.Contains(in.Reviewer, "/"):
		var asked []string
		asked, err = a.t.Reviews.RequestTeam(r.Context(), cp, tx, c.convActor(), in.Reviewer, in.Note, in.One, func(t store.User) bool {
			return a.d.Authz.Can(r.Context(), authz.ActorOf(t), authz.ProjectLand, authz.ProjectRes(p))
		})
		if created = len(asked) > 0; created {
			a.auditProject(r, c, p, audit.ReviewTeamRequested, "change", strconv.FormatUint(tx, 10))
		}
	case in.One:
		fail(w, http.StatusUnprocessableEntity, "invalid", "«one» solo vale con un equipo (organización/equipo).")
		return
	default:
		_, created, err = a.t.Reviews.Request(r.Context(), cp, tx, c.convActor(), in.Reviewer, in.Note)
	}
	if err != nil {
		a.failReviewRequest(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	a.writeChangeRequests(w, r, cp, tx, status)
}

func (a *API) changeReviewWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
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
		a.failReviewRequest(w, review.ErrNoRequest)
		return
	}
	if err := a.t.Reviews.Withdraw(r.Context(), cp, id, c.convActor()); err != nil {
		a.failReviewRequest(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
