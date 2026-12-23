package api

// La encuesta de una discusión por la API: sus resultados van en la ficha, votar es de personas (como en la web) y cerrar o
// reabrir los votos, de la persona que mantiene el proyecto. La opción se dice por su número, el que enseña la ficha.

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/store"
)

const pollPath = "/api/v1/projects/{org}/{project}/discussions/{number}/poll"

type pollOptionJSON struct {
	Number int    `json:"number"` // desde 1, en el orden de la encuesta
	Label  string `json:"label"`
	Votes  int    `json:"votes"`
	Mine   bool   `json:"mine,omitempty"` // la que votó quien llama
}

type pollJSON struct {
	Closed  bool             `json:"closed"`
	Total   int              `json:"total"`
	Voted   bool             `json:"voted"` // quien llama ya votó
	Options []pollOptionJSON `json:"options"`
	// ClosesAt es la fecha de cierre; pasada, `closed` es true.
	ClosesAt *time.Time `json:"closes_at,omitempty"`
	// Multiple: se pueden elegir varias. `total` cuenta votos y `voters` personas; sin varias respuestas coinciden.
	Multiple bool `json:"multiple"`
	Voters   int  `json:"voters"`
}

type pollVoteIn struct {
	Option int `json:"option,omitempty"`
	// Options son varios números, en una encuesta de varias respuestas; en lugar de `option`.
	Options []int `json:"options,omitempty"`
}

type pollCloseIn struct {
	Closed *bool `json:"closed"`
}

func (a *API) registerPolls() {
	a.handle("PUT "+pollPath+"/vote", a.need(a.pollVote))
	a.handle("DELETE "+pollPath+"/vote", a.need(a.pollUnvote))
	a.handle("PATCH "+pollPath, a.need(a.pollClose))
}

// pollData son los resultados y, por número, el id de cada opción; viewer es quien llama (nil: sin cuenta).
func (a *API) pollData(ctx context.Context, d store.Discussion, viewer *uuid.UUID) (pollJSON, []uuid.UUID, error) {
	p, err := a.com.Com.PollOf(ctx, d, viewer)
	if err != nil {
		return pollJSON{}, nil, err
	}
	out := pollJSON{Closed: p.Closed, Total: p.Total, Voted: p.Voted, Options: []pollOptionJSON{}, ClosesAt: p.ClosesAt, Multiple: p.Multiple, Voters: p.Voters}
	ids := make([]uuid.UUID, len(p.Options))
	for i, o := range p.Options {
		ids[i] = o.ID
		out.Options = append(out.Options, pollOptionJSON{Number: i + 1, Label: o.Label, Votes: o.Votes, Mine: o.Mine})
	}
	return out, ids, nil
}

// pollOn es la discusión con encuesta de la ruta y la cuenta de quien llama.
func (a *API) pollOn(w http.ResponseWriter, r *http.Request, c caller) (store.Project, store.Discussion, store.User, bool) {
	var none store.Discussion
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return store.Project{}, none, store.User{}, false
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, none, store.User{}, false
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return p, none, store.User{}, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return p, none, u, false
	}
	d, found := a.discussionFor(w, r, p, u, n)
	if !found {
		return p, none, u, false
	}
	if !d.Poll {
		fail(w, http.StatusNotFound, "not_found", "Esa discusión no tiene encuesta.")
		return p, none, u, false
	}
	return p, d, u, true
}

func (a *API) pollVote(w http.ResponseWriter, r *http.Request, c caller) { a.castPoll(w, r, c, true) }
func (a *API) pollUnvote(w http.ResponseWriter, r *http.Request, c caller) {
	a.castPoll(w, r, c, false)
}

func (a *API) castPoll(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", community.ErrAgentVote.Error()+".")
		return
	}
	p, d, u, good := a.pollOn(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	var options []uuid.UUID
	if on {
		var in pollVoteIn
		if !strictJSON(w, r, &in) {
			return
		}
		_, ids, err := a.pollData(ctx, d, &u.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la encuesta.")
			return
		}
		picked := in.Options
		if len(picked) == 0 {
			picked = []int{in.Option}
		} else if in.Option != 0 {
			failDetails(w, http.StatusBadRequest, "invalid_request", "Manda `option` o `options`, no las dos.", campoerr.Dato{Field: "options", Expected: "option u options"})
			return
		}
		for _, n := range picked {
			if n < 1 || n > len(ids) {
				failDetails(w, http.StatusBadRequest, "invalid_request", "option es el número de una opción de la encuesta, de 1 a "+strconv.Itoa(len(ids))+".",
					campoerr.Dato{Field: "option", Min: 1, Max: len(ids)})
				return
			}
			options = append(options, ids[n-1])
		}
		if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return
		}
		ctx = r.Context()
	}
	var err error
	if on {
		err = a.com.Com.VotePollMany(ctx, u, d, options)
	} else {
		err = a.com.Com.UnvotePoll(ctx, u, d)
	}
	if err != nil {
		a.failVote(w, err)
		return
	}
	out, _, err := a.pollData(ctx, d, &u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la encuesta.")
		return
	}
	ok(w, out)
}

// pollClose cierra o reabre los votos. Es moderar: lo hace una persona que mantiene el proyecto.
func (a *API) pollClose(w http.ResponseWriter, r *http.Request, c caller) {
	p, d, u, good := a.pollOn(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.discussionModerator(ctx, c, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in pollCloseIn
	if !strictJSON(w, r, &in) {
		return
	}
	if in.Closed == nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "Falta `closed` (true o false).", campoerr.Dato{Field: "closed", Allowed: []string{"true", "false"}})
		return
	}
	if err := a.com.Com.SetPollClosed(ctx, d, *in.Closed); err != nil {
		a.failCommunity(w, err)
		return
	}
	d.PollClosed = *in.Closed
	if !*in.Closed && community.PollEnded(d, time.Now()) { // reabrir quitó la fecha pasada
		d.PollClosesAt = pgtype.Timestamptz{}
	}
	out, _, err := a.pollData(ctx, d, &u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la encuesta.")
		return
	}
	ok(w, out)
}
