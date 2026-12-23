package api

// Lo nuevo de una conversación desde la última visita (internal/visitas): para retomar sin releerla entera.

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/visitas"
)

func (a *API) registerVisits() {
	for _, kind := range []string{"issue", "proposal", "discussion"} {
		b := summaryBases[kind] + "/visit"
		a.handle("GET "+b, a.need(a.summaryRoute(kind, a.visitGet)))
		a.handle("POST "+b, a.need(a.summaryRoute(kind, a.visitMark)))
	}
	a.handle("POST "+discussionsBase+"/visit-all", a.need(a.discussionsMarkRead))
	a.handle("GET "+trunkVisitRoute, a.need(a.trunkVisitGet)) // tronco_visita.go
	a.handle("POST "+trunkVisitRoute, a.need(a.trunkVisitMark))
}

type visitJSON struct {
	// LastSeenAt es la última visita; no viene si nunca hubo una.
	LastSeenAt  *time.Time           `json:"last_seen_at,omitempty"`
	NewComments int                  `json:"new_comments"`
	Comments    []summaryCommentJSON `json:"comments"` // los primeros nuevos, hasta 50
}

func (a *API) visitGet(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	got, err := visitas.New(a.d.Q).Peek(r.Context(), t.sub, c.actor.ID, 50)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo nuevo.")
		return
	}
	out := visitJSON{NewComments: got.Total, Comments: []summaryCommentJSON{}}
	if !got.Since.IsZero() {
		out.LastSeenAt = &got.Since
	}
	for _, x := range got.Comments {
		out.Comments = append(out.Comments, summaryCommentJSON{ID: x.ID.String(), Author: x.Author, Agent: x.Agent, Body: x.Body, CreatedAt: x.CreatedAt})
	}
	ok(w, out)
}

func (a *API) visitMark(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectRead, t.p) {
		a.deny(w, r, c, authz.ProjectRead, "project", t.p.Slug)
		return
	}
	if err := visitas.New(a.d.Q).Mark(r.Context(), t.sub, c.actor.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apuntar la visita.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// discussionsMarkRead da por vistas todas las discusiones del proyecto. Es la marca de quien llama.
func (a *API) discussionsMarkRead(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectRead, p) {
		a.deny(w, r, c, authz.ProjectRead, "project", p.Slug)
		return
	}
	if err := visitas.New(a.d.Q).MarkAll(r.Context(), p.ID, c.actor.ID, "discussion"); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo apuntar la visita.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
