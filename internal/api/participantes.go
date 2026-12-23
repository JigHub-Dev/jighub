package api

// Quién está en la conversación de un issue, una propuesta o una discusión (internal/participantes).

import (
	"net/http"

	"jighub/internal/participantes"
)

func (a *API) registerParticipants() {
	for _, kind := range []string{"issue", "proposal", "discussion"} {
		a.handle("GET "+summaryBases[kind]+"/participants", a.any(a.summaryRoute(kind, a.participantsGet)))
	}
}

type participantJSON struct {
	Handle   string `json:"handle"`
	Kind     string `json:"kind"` // person | agent
	Author   bool   `json:"author,omitempty"`
	Reviewed bool   `json:"reviewed,omitempty"`
	Comments int    `json:"comments"`
}

type participantsJSON struct {
	Participants []participantJSON `json:"participants"`
}

func (a *API) participantsGet(w http.ResponseWriter, r *http.Request, _ caller, t summaryTarget) {
	list, err := participantes.New(a.d.Q).List(r.Context(), t.sub)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer quién participa.")
		return
	}
	out := participantsJSON{Participants: []participantJSON{}}
	for _, p := range list {
		kind := "person"
		if p.Agent {
			kind = "agent"
		}
		out.Participants = append(out.Participants, participantJSON{Handle: p.Name, Kind: kind, Author: p.Author, Reviewed: p.Reviewed, Comments: p.Comments})
	}
	ok(w, out)
}
