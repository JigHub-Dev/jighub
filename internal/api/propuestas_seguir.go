package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"jighub/internal/conv"
)

// propSubscribe: PUT /proposals/{number}/subscription con {"state":"subscribed"|"muted"|"muted_all"}. Sin cuerpo, seguirla.
func (a *API) propSubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	var in subscriptionIn
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, "invalid_request", "El cuerpo debe ser JSON válido.")
		return
	}
	if in.State == "" {
		in.State = conv.SubSubscribed
	}
	if in.State != conv.SubSubscribed && in.State != conv.SubMuted && in.State != conv.SubMutedAll {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`state` es `subscribed`, `muted` o `muted_all`.")
		return
	}
	if err := a.prop.Props.SetFollow(r.Context(), p, pr.Number, c.actor.ID, in.State); err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, subscriptionOut{State: in.State})
}

// propUnsubscribe: DELETE /proposals/{number}/subscription. Quita lo elegido; es idempotente.
func (a *API) propUnsubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if err := a.prop.Props.ClearFollow(r.Context(), p, pr.Number, c.actor.ID); err != nil {
		a.failProp(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
