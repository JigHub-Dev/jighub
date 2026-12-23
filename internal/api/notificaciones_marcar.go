package api

// Marcar un aviso o una mención propios como vistos o hechos, o guardarlos y quitarlos de «Guardados». Cada cuenta toca solo
// los suyos (un agente, los de su bandeja, no los de su responsable) y un token solo los que ese mismo token puede leer.

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type notificationMark struct {
	State string `json:"state,omitempty"` // vista o hecha
	Saved *bool  `json:"saved,omitempty"` // true guarda, false quita; va sin state
}

type notificationMarked struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Saved bool   `json:"saved"`
}

func (a *API) markNotification(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	missing := func() { fail(w, http.StatusNotFound, "not_found", "No tienes ese aviso.") }
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	mention, errMention := uuid.Parse(r.PathValue("id"))
	if err != nil && errMention != nil {
		missing()
		return
	}
	var in notificationMark
	if !readJSON(w, r, &in) {
		return
	}
	if in.Saved != nil && in.State != "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "state y saved van por separado.")
		return
	}
	if in.Saved == nil && in.State != "vista" && in.State != "hecha" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "state es «vista» o «hecha»; para guardar o quitar, manda saved.")
		return
	}
	if errMention == nil {
		a.markMention(w, r, c, mention, in)
		return
	}
	n, err := a.d.Q.GetNotification(ctx, store.GetNotificationParams{ID: id, UserID: c.actor.ID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !notify.NewReader(a.d.Q).ShowsToToken(ctx, c.actor, n.Kind, n.ProjectID, n.Detail) {
		missing()
		return
	}
	if err == nil {
		if in.Saved != nil {
			err = a.d.Q.SaveNotification(ctx, store.SaveNotificationParams{ID: id, UserID: c.actor.ID, Saved: *in.Saved})
		} else if in.State == "hecha" {
			err = a.d.Q.MarkNotificationDone(ctx, store.MarkNotificationDoneParams{ID: id, UserID: c.actor.ID})
		} else {
			err = a.d.Q.MarkNotificationSeen(ctx, store.MarkNotificationSeenParams{ID: id, UserID: c.actor.ID})
		}
	}
	if err == nil { // «vista» sobre una ya hecha no la reabre y una hecha no se guarda: se contesta cómo quedó
		n, err = a.d.Q.GetNotification(ctx, store.GetNotificationParams{ID: id, UserID: c.actor.ID})
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar el aviso.")
		return
	}
	ok(w, notificationMarked{ID: strconv.FormatInt(n.ID, 10), State: n.State, Saved: n.SavedAt.Valid})
}
