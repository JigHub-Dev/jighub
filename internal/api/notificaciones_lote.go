package api

// Marcar varios avisos de una vez: lo mismo que PUT /user/notifications/{id}, uno detrás de otro, con los mismos permisos y
// diciendo qué pasó con cada uno.
//
//	POST /api/v1/user/notifications/bulk  {"ids": ["12", "34"], "state": "hecha"}

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/authz"
)

// notificationBulkMax es cuántos avisos entran en una petición, como en los issues.
const notificationBulkMax = issueBulkMax

type notificationBulkIn struct {
	IDs []string `json:"ids"`
	notificationMark
}

type notificationBulkFailure struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type notificationBulkOut struct {
	Done   []notificationMarked      `json:"done"`
	Failed []notificationBulkFailure `json:"failed"`
}

func (a *API) notificationsBulk(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	var in notificationBulkIn
	if !readJSON(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > notificationBulkMax {
		fail(w, http.StatusUnprocessableEntity, "invalid", "ids lleva de 1 a "+strconv.Itoa(notificationBulkMax)+" avisos.")
		return
	}
	until, problem := in.valid(time.Now())
	if problem != "" {
		failMark(w, problem)
		return
	}
	out := notificationBulkOut{Done: []notificationMarked{}, Failed: []notificationBulkFailure{}}
	seen := make([]string, 0, len(in.IDs))
	for _, id := range in.IDs {
		if slices.Contains(seen, id) {
			continue
		}
		seen = append(seen, id)
		if ctx.Err() != nil { // lo hecho queda dicho; lo que falta se repite
			out.Failed = append(out.Failed, notificationBulkFailure{ID: id, Code: "not_done", Message: said(w, "No dio tiempo: repite con los que faltan.")})
			continue
		}
		one := &errorCapture{header: http.Header{}}
		a.markOne(one, r, c, id, in.notificationMark, until)
		var got struct {
			notificationMarked
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		switch err := json.Unmarshal(one.body.Bytes(), &got); {
		case err != nil:
			out.Failed = append(out.Failed, notificationBulkFailure{ID: id, Code: "server_error", Message: said(w, "No se pudo marcar el aviso.")})
		case got.Error != nil:
			out.Failed = append(out.Failed, notificationBulkFailure{ID: id, Code: got.Error.Code, Message: said(w, got.Error.Message)})
		default:
			out.Done = append(out.Done, got.notificationMarked)
		}
	}
	ok(w, out)
}
