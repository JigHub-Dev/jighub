package api

// El aviso de la pantalla de entrada: GET y PUT /api/v1/instance/signin-notice, lo mismo que «jighub admin aviso-entrada»
// (internal/avisoentrada). Solo para la persona que administra la instalación.

import (
	"errors"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/avisoentrada"
)

func (a *API) registerSignInNotice() {
	a.handle("GET /api/v1/instance/signin-notice", a.need(a.signInNoticeGet))
	a.handle("PUT /api/v1/instance/signin-notice", a.need(a.signInNoticePut))
}

type signInNoticeJSON struct {
	Text string `json:"text"` // vacío: no hay aviso
}

type signInNoticeIn struct {
	Text *string `json:"text"`
}

// signInNoticeReady pasa a quien administra la instalación; para escribir, además con un token que no sea solo de lectura.
func (a *API) signInNoticeReady(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "signin-notice")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return true
}

func (a *API) signInNoticeGet(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.signInNoticeReady(w, r, c, false) {
		return
	}
	text, err := avisoentrada.Read(r.Context(), a.d.Q)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer el aviso.")
		return
	}
	ok(w, signInNoticeJSON{Text: text})
}

func (a *API) signInNoticePut(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.signInNoticeReady(w, r, c, true) {
		return
	}
	var in signInNoticeIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Text == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `text`; vacío quita el aviso.")
		return
	}
	by := c.actor.ID
	text, err := avisoentrada.Write(r.Context(), a.d.Q, *in.Text, &by, audit.Event{IP: c.ip}.By(c.actor))
	if errors.Is(err, avisoentrada.ErrInvalid) {
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo guardar el aviso.")
		return
	}
	ok(w, signInNoticeJSON{Text: text})
}
