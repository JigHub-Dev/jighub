package api

// Qué conversaciones de un proyecto tienen comentarios nuevos desde que las visitaste (internal/visitas).

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/visitas"
)

func (a *API) registerUnread() {
	a.handle("GET /api/v1/projects/{org}/{project}/unseen", a.need(a.unreadList))
}

type unreadJSON struct {
	Kind        string    `json:"kind"`
	Number      int       `json:"number"`
	NewComments int       `json:"new_comments"`
	LastAt      time.Time `json:"last_at"`
}

type unreadListJSON struct {
	Conversations []unreadJSON `json:"conversations"`
	// Truncated: se llegó al tope y puede haber más con algo sin ver.
	Truncated bool `json:"truncated,omitempty"`
}

func (a *API) unreadList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectRead, p) {
		a.deny(w, r, c, authz.ProjectRead, "project", p.Slug)
		return
	}
	got, err := visitas.New(a.d.Q).Unread(r.Context(), p.ID, c.actor.ID, a.discussionModerator(r.Context(), c, p))
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo nuevo.")
		return
	}
	out := unreadListJSON{Conversations: []unreadJSON{}, Truncated: len(got) >= visitas.MaxUnread}
	for _, x := range got {
		out.Conversations = append(out.Conversations, unreadJSON{Kind: x.Kind, Number: x.Number, NewComments: x.New, LastAt: x.LastAt})
	}
	ok(w, out)
}
