package api

// Seguir o silenciar una discusión por la API, como un issue (issues_interaccion.go): pide project.read y cuenta. La oculta,
// para quien no modera, no existe.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/conv"
)

const discussionSubscriptionPath = discussionsBase + "/{number}/subscription"

func init() {
	// Es de quien llama y no cambia el proyecto: vale también archivado.
	personalWrites = append(personalWrites, "/discussions/{number}/subscription")
	docs["PUT "+projectGroup+"/discussions/{number}/subscription"] = opDoc{Tag: tDiscs, Summary: "Seguir o silenciar una discusión", Perm: authz.ProjectRead, Body: subscriptionIn{}, Resp: subscriptionOut{},
		Desc: "`state`: `subscribed` (por defecto, también con cuerpo vacío) o `muted`. Quien abre, comenta o es mencionado queda suscrito solo; quien la sigue recibe en la web los comentarios nuevos y quien la silencia solo las menciones que le nombran. La ficha dice el estado de quien llama en `subscription`."}
	docs["DELETE "+projectGroup+"/discussions/{number}/subscription"] = opDoc{Tag: tDiscs, Summary: "Quitar la suscripción o el silencio de una discusión", Perm: authz.ProjectRead, NoContent: true,
		Desc: "Vuelve a lo automático: sin suscripción hasta que quien llama comente o la mencionen. Es idempotente."}
}

// discussionSubject lee la discusión de la ruta para quien puede verla y da su sujeto de conversación.
func (a *API) discussionSubject(w http.ResponseWriter, r *http.Request, c caller) (conv.Subject, bool) {
	_, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return conv.Subject{}, false
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return conv.Subject{}, false
	}
	return conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, true
}

// discussionSubscribe: PUT /discussions/{number}/subscription con {"state":"subscribed"|"muted"}. Sin cuerpo, suscribe.
func (a *API) discussionSubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	sub, good := a.discussionSubject(w, r, c)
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
	if in.State != conv.SubSubscribed && in.State != conv.SubMuted {
		fail(w, http.StatusUnprocessableEntity, "invalid", conv.ErrBadSubscription.Error())
		return
	}
	if err := a.iss.Conv.SetSubscription(r.Context(), sub, c.actor.ID, in.State); err != nil {
		a.failConv(w, err)
		return
	}
	ok(w, subscriptionOut{State: in.State})
}

// discussionUnsubscribe: DELETE /discussions/{number}/subscription. Es idempotente.
func (a *API) discussionUnsubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	sub, good := a.discussionSubject(w, r, c)
	if !good {
		return
	}
	if _, err := a.iss.Conv.ClearSubscription(r.Context(), sub, c.actor.ID); err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
