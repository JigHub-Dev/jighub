package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Pedir revisión de una propuesta, como en la web (internal/web/propuestas_revision.go): lo hace quien puede unir, o quien la
// propuso si es miembro, y solo se le puede pedir a quien puede unir. La negativa es la misma para una cuenta que no existe.

type reviewerJSON struct {
	User        string    `json:"user"`
	Kind        string    `json:"kind"`
	Answered    bool      `json:"answered"`
	RequestedAt time.Time `json:"requested_at"`
}

type reviewersJSON struct {
	Reviewers []reviewerJSON `json:"reviewers"`
}

type reviewerIn struct {
	User string `json:"user"`
}

// reviewerProp lee el proyecto y la propuesta; con write, además exige project.comment y pasa las mismas puertas que comentar.
func (a *API) reviewerProp(w http.ResponseWriter, r *http.Request, c caller, write bool) (*http.Request, store.Project, proposals.Proposal, bool) {
	var none proposals.Proposal
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return r, p, none, false
	}
	if write {
		if !a.can(r.Context(), c, authz.ProjectComment, p) {
			a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
			return r, p, none, false
		}
		if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return r, p, none, false
		}
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return r, p, none, false
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return r, p, none, false
	}
	return r, p, pr, true
}

func (a *API) mayAskReview(ctx context.Context, c caller, p store.Project, pr proposals.Proposal) bool {
	return a.can(ctx, c, authz.ProjectLand, p) || pr.Author.ID == c.actor.ID && a.member(ctx, c, p)
}

// writeReviewers contesta a quién se le pidió, si quien llama puede saberlo (si no, la lista vacía).
func (a *API) writeReviewers(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal) {
	all, err := a.prop.Props.ReviewRequests(r.Context(), p, pr.Number)
	if err != nil {
		a.failProp(w, err)
		return
	}
	asked := slices.ContainsFunc(all, func(q proposals.ReviewRequest) bool { return q.UserID == c.actor.ID })
	out := reviewersJSON{Reviewers: []reviewerJSON{}}
	if !c.actor.IsAnonymous() && (asked || a.member(r.Context(), c, p) || a.mayAskReview(r.Context(), c, p, pr)) {
		for _, q := range all {
			out.Reviewers = append(out.Reviewers, reviewerJSON{User: q.Handle, Kind: q.Kind, Answered: q.Answered, RequestedAt: q.At})
		}
	}
	ok(w, out)
}

func (a *API) reviewerUser(ctx context.Context, name string) (store.User, bool, error) {
	handle := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if handle == "" {
		return store.User{}, false, nil
	}
	u, err := antes.User(ctx, a.d.Q, handle) // también con su nombre de antes
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, false, nil
	}
	return u, err == nil, err
}

func (a *API) propReviewers(w http.ResponseWriter, r *http.Request, c caller) {
	if r, p, pr, good := a.reviewerProp(w, r, c, false); good {
		a.writeReviewers(w, r, c, p, pr)
	}
}

func (a *API) propAskReview(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, true)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.mayAskReview(ctx, c, p, pr) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	var in reviewerIn
	if !readJSON(w, r, &in) {
		return
	}
	if name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.User), "@")); strings.Contains(name, "/") {
		a.propAskTeam(w, r, c, p, pr, name)
		return
	}
	target, found, err := a.reviewerUser(ctx, in.User)
	if err != nil {
		a.failProp(w, err)
		return
	}
	// authz sobre la cuenta nombrada, no sobre quien pide.
	if !found || !a.d.Authz.Can(ctx, authz.ActorOf(target), authz.ProjectLand, authz.ProjectRes(p)) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Solo se le puede pedir a quien puede unir en este proyecto.")
		return
	}
	asker, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		a.failProp(w, err)
		return
	}
	if _, err := a.prop.Props.AskReview(ctx, p, pr, asker, target); err != nil {
		a.failProp(w, err)
		return
	}
	a.writeReviewers(w, r, c, p, pr)
}

// propAskTeam pide la revisión a las personas de un equipo («org/equipo») que pueden unir aquí.
func (a *API) propAskTeam(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal, name string) {
	ctx := r.Context()
	asker, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		a.failProp(w, err)
		return
	}
	org, team, _ := strings.Cut(name, "/")
	_, found, err := a.prop.Props.AskTeamReview(ctx, p, pr, asker, org, team, func(t store.User) bool {
		return a.d.Authz.Can(ctx, authz.ActorOf(t), authz.ProjectLand, authz.ProjectRes(p))
	})
	if err != nil {
		a.failProp(w, err)
		return
	}
	if !found {
		fail(w, http.StatusUnprocessableEntity, "invalid", "No hay ningún equipo con ese nombre al que puedas pedírselo.")
		return
	}
	a.writeReviewers(w, r, c, p, pr)
}

func (a *API) propDropReview(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, pr, good := a.reviewerProp(w, r, c, true)
	if !good {
		return
	}
	ctx := r.Context()
	target, found, err := a.reviewerUser(ctx, r.PathValue("user"))
	if err != nil {
		a.failProp(w, err)
		return
	}
	// La persona a la que se le pidió también puede quitarse.
	if !a.mayAskReview(ctx, c, p, pr) && (!found || target.ID != c.actor.ID) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if found {
		if _, err := a.prop.Props.DropReview(ctx, p, pr.Number, target.ID, c.actor); err != nil {
			a.failProp(w, err)
			return
		}
	}
	a.writeReviewers(w, r, c, p, pr)
}
