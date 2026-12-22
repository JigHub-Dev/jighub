package api

import (
	"net/http"

	"jighub/internal/proposals"
)

// El diff entero de una propuesta, el mismo que la web da en «/propuestas/{n}.diff». Lo ve quien ve la propuesta.

type propDiffJSON struct {
	Number  int    `json:"number"`
	Version int    `json:"version"`
	BaseTx  uint64 `json:"base_tx"`
	Diff    string `json:"diff"`
	// Omitted son los archivos que cambian y cuyo contenido no va en `diff` (binarios o demasiado grandes).
	Omitted []string `json:"omitted,omitempty"`
}

func (a *API) propDiff(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	ctx, release, err := a.prop.Props.ReserveView(r.Context(), pr) // el mismo tope que verla
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	cs, err := a.prop.Props.Changes(r.Context(), pr, 0)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los cambios de la propuesta.")
		return
	}
	body, err := proposals.Patch(cs)
	if err != nil { // solo pasa si se borró la copia
		fail(w, http.StatusGone, "gone", err.Error())
		return
	}
	out := propDiffJSON{Number: pr.Number, Version: pr.Rev, BaseTx: pr.BaseTx, Diff: string(body)}
	for _, ch := range cs {
		if ch.Binary || ch.NotCompared() {
			out.Omitted = append(out.Omitted, ch.Path)
		}
	}
	okDiff(w, out)
}
