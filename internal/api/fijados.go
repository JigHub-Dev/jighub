package api

// El comentario fijado arriba de un issue, una propuesta o una discusión (internal/fijados).

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/fijados"
)

func (a *API) registerPins() {
	for _, kind := range []string{"issue", "proposal", "discussion"} {
		b := summaryBases[kind] + "/pin"
		a.handle("GET "+b, a.any(a.summaryRoute(kind, a.pinGet)))
		a.handle("PUT "+b, a.need(a.summaryRoute(kind, a.pinSet)))
		a.handle("DELETE "+b, a.need(a.summaryRoute(kind, a.pinRemove)))
	}
}

type pinJSON struct {
	CommentID string    `json:"comment_id"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent,omitempty"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	PinnedBy  string    `json:"pinned_by,omitempty"`
	PinnedAt  time.Time `json:"pinned_at"`
}

type pinStateJSON struct {
	Pin *pinJSON `json:"pin"`
}

type pinIn struct {
	CommentID string `json:"comment_id"`
}

func (a *API) pinWrite(w http.ResponseWriter, p *fijados.Pin, err error) {
	switch {
	case errors.Is(err, fijados.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, fijados.ErrComment):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	case p == nil:
		ok(w, pinStateJSON{})
	default:
		ok(w, pinStateJSON{Pin: &pinJSON{CommentID: p.CommentID.String(), Author: p.Author, Agent: p.Agent, Body: p.Body, CreatedAt: p.CreatedAt, PinnedBy: p.PinnedBy, PinnedAt: p.PinnedAt}})
	}
}

func (a *API) pinGet(w http.ResponseWriter, r *http.Request, _ caller, t summaryTarget) {
	p, err := fijados.New(a.d.Q).Get(r.Context(), t.sub)
	a.pinWrite(w, p, err)
}

func (a *API) pinSet(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectLand, t.p) {
		a.deny(w, r, c, authz.ProjectLand, "project", t.p.Slug)
		return
	}
	var in pinIn
	if !readStrict(w, r, &in) {
		return
	}
	id, err := uuid.Parse(in.CommentID)
	if err != nil {
		a.pinWrite(w, nil, fijados.ErrComment)
		return
	}
	s := fijados.New(a.d.Q)
	if err := s.Set(r.Context(), t.sub, id, c.actor.ID); err != nil {
		a.pinWrite(w, nil, err)
		return
	}
	a.auditProject(r, c, t.p, audit.CommentPinned, t.sub.Kind, t.sub.Key)
	p, err := s.Get(r.Context(), t.sub)
	a.pinWrite(w, p, err)
}

func (a *API) pinRemove(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectLand, t.p) {
		a.deny(w, r, c, authz.ProjectLand, "project", t.p.Slug)
		return
	}
	if err := fijados.New(a.d.Q).Remove(r.Context(), t.sub); err != nil {
		a.pinWrite(w, nil, err)
		return
	}
	a.auditProject(r, c, t.p, audit.CommentUnpinned, t.sub.Kind, t.sub.Key)
	w.WriteHeader(http.StatusNoContent)
}
