package api

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
)

// Responsables de una propuesta: se asignan como los de un issue (internal/issues/propuestas.go) y piden el mismo
// permiso, project.land.

type proposalAssigneesJSON struct {
	Assignees []assigneeJSON `json:"assignees"`
}

type proposalAssigneeIn struct {
	User string `json:"user"`
}

func (a *API) propAssignees(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, pr, good := a.reviewerProp(w, r, c, false)
	if !good {
		return
	}
	_, _, cp, _ := a.projectFor(w, r, c)
	all, err := a.iss.Issues.ProposalAssignees(r.Context(), cp, pr.Number)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := proposalAssigneesJSON{Assignees: []assigneeJSON{}}
	for _, x := range all {
		out.Assignees = append(out.Assignees, assigneeJSON{Handle: x.Name, Kind: x.Kind})
	}
	ok(w, out)
}

func (a *API) propAssign(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, true)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	var in proposalAssigneeIn
	if !readJSON(w, r, &in) {
		return
	}
	_, _, cp, _ := a.projectFor(w, r, c)
	if err := a.iss.Issues.AssignProposal(r.Context(), cp, pr.Number, pr.Title, c.convActor(), c.ownName(in.User), false); err != nil {
		a.failIssue(w, err)
		return
	}
	a.propAssignees(w, r, c)
}

func (a *API) propUnassign(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, true)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	_, _, cp, _ := a.projectFor(w, r, c)
	if err := a.iss.Issues.UnassignProposal(r.Context(), cp, pr.Number, c.convActor(), c.ownName(r.PathValue("user"))); err != nil {
		a.failIssue(w, err)
		return
	}
	a.propAssignees(w, r, c)
}
