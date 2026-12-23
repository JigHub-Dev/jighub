package api

import (
	"net/http"

	"jighub/internal/boards"
)

type boardRolloverIn struct {
	// To es la iteración de destino (id o título); sin ella, la siguiente por fecha.
	To string `json:"to,omitempty"`
}

type boardRolloverOut struct {
	Moved int           `json:"moved"`
	To    iterationJSON `json:"to"`
}

// boardIterationRollover pasa lo abierto de una iteración a otra (boards.Service.RollIteration, el mismo que la web).
func (a *boardAPI) boardIterationRollover(w http.ResponseWriter, r *http.Request, c caller) {
	b, f, good := a.editField(w, r, c)
	if !good {
		return
	}
	cur, found := iterationFrom(f, r.PathValue("iteration"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", boards.ErrIteration.Error())
		return
	}
	var in boardRolloverIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	out, err := a.Boards.RollIteration(r.Context(), b, a.Access, c.actor, cur.ID, in.To, a.boardActor(c).Name)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, boardRolloverOut{Moved: out.Moved, To: iterationView(out.To)})
}
