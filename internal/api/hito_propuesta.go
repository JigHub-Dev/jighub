package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// El hito de una propuesta (internal/issues/hito_propuesta.go). Se pone como el de un issue y pide el mismo permiso,
// project.land.

type propMilestoneJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"` // open | closed
}

type propMilestoneOut struct {
	Milestone *propMilestoneJSON `json:"milestone"` // null sin hito
}

type propMilestoneIn struct {
	Milestone *string `json:"milestone"` // título o id; "" lo quita
}

type milestoneProposalJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"` // open | merged | closed
	Draft  bool   `json:"draft,omitempty"`
	Author string `json:"author"`
}

type milestoneProposalsJSON struct {
	Open   int                     `json:"open"`
	Merged int                     `json:"merged"`
	Closed int                     `json:"closed"`
	Items  []milestoneProposalJSON `json:"items"` // las primeras 50, abiertas delante; las demás, con q=hito:<título>
}

// propMilestoneOf es el hito de una propuesta para la respuesta; nil sin hito o con los issues apagados.
func (a *API) propMilestoneOf(ctx context.Context, p store.Project, cp conv.Project, number int) (*propMilestoneJSON, error) {
	if a.iss.Issues == nil || p.IssuesOff {
		return nil, nil
	}
	m, err := a.iss.Issues.ProposalMilestone(ctx, cp, number)
	if err != nil || m == nil {
		return nil, err
	}
	return &propMilestoneJSON{ID: m.ID.String(), Title: m.Title, State: m.State}, nil
}

// milestoneProposalsView son las propuestas de un hito para su detalle.
func milestoneProposalsView(m issues.MilestoneProposals) milestoneProposalsJSON {
	out := milestoneProposalsJSON{Open: m.Open, Merged: m.Merged, Closed: m.Closed, Items: []milestoneProposalJSON{}}
	for _, x := range m.Items {
		out.Items = append(out.Items, milestoneProposalJSON{Number: x.Number, Title: x.Title, State: x.State, Draft: x.Draft, Author: x.Author})
	}
	return out
}

func (a *API) propSetMilestone(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, true)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", pr.ID.String())
		return
	}
	if a.iss.Issues == nil || p.IssuesOff {
		fail(w, http.StatusNotFound, "section_off", "Este proyecto tiene apagados los issues, y los hitos van con ellos.")
		return
	}
	var in propMilestoneIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Milestone == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta milestone: el título o el id del hito, o \"\" para quitarlo.")
		return
	}
	_, _, cp, _ := a.projectFor(w, r, c)
	var id *uuid.UUID
	if ref := strings.TrimSpace(*in.Milestone); ref != "" {
		if parsed, err := uuid.Parse(ref); err == nil {
			id = &parsed
		} else {
			m, err := a.milestoneByTitle(r.Context(), cp, ref)
			if err != nil {
				a.failIssue(w, err)
				return
			}
			id = &m.ID
		}
	}
	if err := a.iss.Issues.SetProposalMilestone(r.Context(), cp, pr.Number, c.convActor(), id); err != nil {
		a.failIssue(w, err)
		return
	}
	// Tras escribir, «sin hito» y «no se pudo leer» no son lo mismo.
	m, err := a.iss.Issues.ProposalMilestone(r.Context(), cp, pr.Number)
	if err != nil {
		slog.ErrorContext(r.Context(), "api: hito de propuesta guardado sin poder leerlo", "propuesta", pr.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "El hito se guardó, pero no se pudo leer de vuelta: pide la propuesta para verlo.")
		return
	}
	out := propMilestoneOut{}
	if m != nil {
		out.Milestone = &propMilestoneJSON{ID: m.ID.String(), Title: m.Title, State: m.State}
	}
	ok(w, out)
}
