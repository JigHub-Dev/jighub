package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/community"
)

type propUndoIn struct {
	Reason string `json:"reason,omitempty"`
}

// propUndo abre una propuesta que deshace una ya unida (proposals.ProposeRevert), igual que el botón de la web: no entra nada
// hasta que pasa por la revisión y alguien la une.
func (a *API) propUndo(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if _, good = a.gateWrite(w, r, c, p, community.ActPropose); !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	var in propUndoIn
	if !decodeBody(w, r, &in) {
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	out, err := a.prop.Props.ProposeRevert(r.Context(), p, u, pr.Number, in.Reason)
	if err != nil {
		a.failProp(w, err)
		return
	}
	if !out.AlreadyOpen {
		w.WriteHeader(http.StatusCreated)
	}
	_ = json.NewEncoder(w).Encode(a.propView(a.projectBase(org.Slug, p.Slug), out))
}
