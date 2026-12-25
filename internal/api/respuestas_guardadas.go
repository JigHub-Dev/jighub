package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/replies"
)

// Respuestas guardadas de quien llama (docs/ISSUES.md, «Respuestas guardadas»): textos que reutiliza al comentar. Son de la
// persona, no de un proyecto; cada ruta pide el permiso `user.saved_replies` y que quien llama sea una persona.
//
//	GET    /api/v1/user/saved-replies        lista paginada, por título
//	POST   /api/v1/user/saved-replies        crea una (title y body; hasta 50 por persona)
//	PATCH  /api/v1/user/saved-replies/{id}   cambia title y/o body
//	DELETE /api/v1/user/saved-replies/{id}   la borra

func (a *API) registerSavedReplies() {
	a.handle("GET /api/v1/user/saved-replies", a.need(a.savedReplyList))
	a.handle("POST /api/v1/user/saved-replies", a.need(a.savedReplyCreate))
	a.handle("PATCH /api/v1/user/saved-replies/{id}", a.need(a.savedReplyPatch))
	a.handle("DELETE /api/v1/user/saved-replies/{id}", a.need(a.savedReplyDelete))
}

type savedReplyJSON struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	URL       string    `json:"url,omitempty"` // la página web; va al guardarla
}

type savedReplyIn struct {
	Title *string `json:"title,omitempty"`
	Body  *string `json:"body,omitempty"`
}

func savedReplyView(r replies.Reply) savedReplyJSON {
	return savedReplyJSON{ID: r.ID.String(), Title: r.Title, Body: r.Body, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// repliesGate comprueba con Can() que quien llama es una persona con el permiso; responde 403 si no.
func (a *API) repliesGate(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserReplies, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserReplies, "user", c.actor.Handle)
		return false
	}
	return true
}

// replySvc son las respuestas y plantillas; las altas usan la base de las conversaciones.
func (a *API) replySvc() *replies.Service {
	var pool *pgxpool.Pool
	if a.iss.Conv != nil {
		pool = a.iss.Conv.Pool()
	}
	return replies.New(a.d.Q, pool)
}

func failReply(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, replies.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, replies.ErrTaken), errors.Is(err, replies.ErrLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, replies.ErrTitle), errors.Is(err, replies.ErrBody):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) savedReplyList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.repliesGate(w, r, c) {
		return
	}
	list, err := a.replySvc().List(r.Context(), c.actor.ID)
	if err != nil {
		failReply(w, err)
		return
	}
	out := make([]savedReplyJSON, 0, len(list))
	for _, x := range list {
		out = append(out, savedReplyView(x))
	}
	if pg, good := paginate(w, r, out, func(x savedReplyJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) savedReplyCreate(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.repliesGate(w, r, c) {
		return
	}
	var in savedReplyIn
	if !readStrict(w, r, &in) {
		return
	}
	x, err := a.replySvc().Create(r.Context(), c.actor.ID, deref(in.Title), deref(in.Body))
	if err != nil {
		failReply(w, err)
		return
	}
	view := savedReplyView(x)
	view.URL = a.webURL("/ajustes/respuestas")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *API) savedReplyPatch(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.repliesGate(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", replies.ErrNotFound.Error())
		return
	}
	var in savedReplyIn
	if !readStrict(w, r, &in) {
		return
	}
	x, err := a.replySvc().Patch(r.Context(), c.actor.ID, id, in.Title, in.Body)
	if err != nil {
		failReply(w, err)
		return
	}
	ok(w, savedReplyView(x))
}

func (a *API) savedReplyDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.repliesGate(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", replies.ErrNotFound.Error())
		return
	}
	if err := a.replySvc().Delete(r.Context(), c.actor.ID, id); err != nil {
		failReply(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
