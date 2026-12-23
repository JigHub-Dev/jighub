package api

// «Recordármelo»: un aviso propio sobre una conversación, a la hora elegida (internal/recordatorios). Con el token de un agente
// es para su responsable, que es quien pide que se lo recuerden.

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/recordatorios"
)

func (a *API) registerReminders() {
	for _, kind := range []string{"issue", "proposal", "discussion"} {
		b := summaryBases[kind] + "/reminder"
		a.handle("GET "+b, a.need(a.summaryRoute(kind, a.reminderGet)))
		a.handle("PUT "+b, a.need(a.summaryRoute(kind, a.reminderSet)))
		a.handle("DELETE "+b, a.need(a.summaryRoute(kind, a.reminderCancel)))
	}
}

type reminderJSON struct {
	At *time.Time `json:"at"` // null: no hay ninguno
}

type reminderIn struct {
	When string `json:"when"`
}

func (a *API) reminderFor(r *http.Request, c caller) uuid.UUID {
	if s := a.sponsorOf(r.Context(), c.actor); s != nil {
		return *s
	}
	return c.actor.ID
}

func reminderTarget(r *http.Request, t summaryTarget) recordatorios.Target {
	return recordatorios.Target{Org: r.PathValue("org"), Project: t.p.Slug, Sub: t.sub}
}

func (a *API) reminderWrite(w http.ResponseWriter, at time.Time, err error) {
	switch {
	case errors.Is(err, recordatorios.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, recordatorios.ErrWhen):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	case at.IsZero():
		ok(w, reminderJSON{})
	default:
		ok(w, reminderJSON{At: &at})
	}
}

func (a *API) reminderGet(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	at, err := recordatorios.New(a.d.Q).Get(r.Context(), a.reminderFor(r, c), reminderTarget(r, t))
	a.reminderWrite(w, at, err)
}

func (a *API) reminderSet(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectRead, t.p) {
		a.deny(w, r, c, authz.ProjectRead, "project", t.p.Slug)
		return
	}
	var in reminderIn
	if !readStrict(w, r, &in) {
		return
	}
	at, err := recordatorios.When(in.When, time.Now())
	if err == nil {
		err = recordatorios.New(a.d.Q).Set(r.Context(), a.reminderFor(r, c), reminderTarget(r, t), at)
	}
	a.reminderWrite(w, at, err)
}

func (a *API) reminderCancel(w http.ResponseWriter, r *http.Request, c caller, t summaryTarget) {
	if !a.can(r.Context(), c, authz.ProjectRead, t.p) {
		a.deny(w, r, c, authz.ProjectRead, "project", t.p.Slug)
		return
	}
	if err := recordatorios.New(a.d.Q).Cancel(r.Context(), a.reminderFor(r, c), reminderTarget(r, t)); err != nil {
		a.reminderWrite(w, time.Time{}, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
