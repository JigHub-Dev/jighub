package api

// Las búsquedas guardadas de quien llama (internal/issues/vistas.go): las de /issues y, con `kind`, las de discusiones y de
// proyectos. Son de la cuenta,
// de una persona o de un agente, y piden `user.community`. Con un token limitado a unos proyectos no existen: su nombre y su
// búsqueda pueden nombrar otros.
//
//	GET    /api/v1/user/issue-views        las suyas (`?kind=`)
//	POST   /api/v1/user/issue-views        guarda una (hasta 20)
//	PATCH  /api/v1/user/issue-views/{id}   cambia name y/o query
//	DELETE /api/v1/user/issue-views/{id}   la borra

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/issues"
)

func (a *API) registerIssueViews() {
	a.handle("GET /api/v1/user/issue-views", a.need(a.issueViewList))
	a.handle("POST /api/v1/user/issue-views", a.need(a.issueViewCreate))
	a.handle("PATCH /api/v1/user/issue-views/{id}", a.need(a.issueViewPatch))
	a.handle("DELETE /api/v1/user/issue-views/{id}", a.need(a.issueViewDelete))
}

type issueViewJSON struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
	Kind  string `json:"kind"` // issues, discusiones o proyectos
}

type issueViewListJSON struct {
	Views []issueViewJSON `json:"views"`
}

type issueViewIn struct {
	Name  *string `json:"name,omitempty"`
	Query *string `json:"query,omitempty"`
	Kind  *string `json:"kind,omitempty"` // al guardar; issues si no se dice
}

func issueViewView(v issues.View) issueViewJSON {
	return issueViewJSON{ID: v.ID.String(), Name: v.Name, Query: v.Search, Kind: v.Kind}
}

func (a *API) issueViewGate(w http.ResponseWriter, r *http.Request, c caller) bool {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserCommunity, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserCommunity, "user", c.actor.Handle)
		return false
	}
	if c.actor.Token.ListsProjects() {
		fail(w, http.StatusForbidden, "forbidden", "Este token está limitado a unos proyectos: las búsquedas guardadas de la cuenta no son suyas.")
		return false
	}
	return true
}

func (a *API) issueViewFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, issues.ErrView):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, issues.ErrViewTaken), errors.Is(err, issues.ErrViewLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, issues.ErrViewKind), errors.Is(err, issues.ErrFilterName), errors.Is(err, issues.ErrFilterSearch), errors.Is(err, issues.ErrFilterTerms):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		slog.ErrorContext(r.Context(), "api: búsquedas guardadas de issues", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) issueViewList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.issueViewGate(w, r, c) {
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = issues.ViewIssues
	}
	if !issues.ValidViewKind(kind) {
		a.issueViewFail(w, r, issues.ErrViewKind)
		return
	}
	list, err := a.iss.Issues.ViewsOf(r.Context(), c.actor.ID, kind)
	if err != nil {
		a.issueViewFail(w, r, err)
		return
	}
	out := issueViewListJSON{Views: make([]issueViewJSON, 0, len(list))}
	for _, v := range list {
		out.Views = append(out.Views, issueViewView(v))
	}
	ok(w, out)
}

func (a *API) issueViewCreate(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.issueViewGate(w, r, c) {
		return
	}
	var in issueViewIn
	if !readStrict(w, r, &in) {
		return
	}
	kind := deref(in.Kind)
	if kind == "" {
		kind = issues.ViewIssues
	}
	if kind == issues.ViewDiscussions { // un filtro que no existe no se guarda
		if _, err := codesearch.ParseDiscussionQuery(deref(in.Query)); err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
	}
	v, err := a.iss.Issues.CreateViewOf(r.Context(), c.actor.ID, kind, deref(in.Name), deref(in.Query))
	if err != nil {
		a.issueViewFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(issueViewView(v))
}

func (a *API) issueViewPatch(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.issueViewGate(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.issueViewFail(w, r, issues.ErrView)
		return
	}
	var in issueViewIn
	if !readStrict(w, r, &in) {
		return
	}
	if in.Query != nil { // como al crearla: un filtro que no existe no se guarda
		ds, err := a.iss.Issues.ViewsOf(r.Context(), c.actor.ID, issues.ViewDiscussions)
		if err != nil {
			a.issueViewFail(w, r, err)
			return
		}
		if slices.ContainsFunc(ds, func(v issues.View) bool { return v.ID == id }) {
			if _, err := codesearch.ParseDiscussionQuery(*in.Query); err != nil {
				fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
				return
			}
		}
	}
	v, err := a.iss.Issues.UpdateView(r.Context(), c.actor.ID, id, in.Name, in.Query)
	if err != nil {
		a.issueViewFail(w, r, err)
		return
	}
	ok(w, issueViewView(v))
}

func (a *API) issueViewDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.issueViewGate(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.issueViewFail(w, r, issues.ErrView)
		return
	}
	if err := a.iss.Issues.DeleteView(r.Context(), c.actor.ID, id); err != nil {
		a.issueViewFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
