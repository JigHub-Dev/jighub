package api

// Las búsquedas de código guardadas de quien llama (internal/searchwatch, docs/diseno/BUSQUEDAS-GUARDADAS.md): la misma lista que
// en /ajustes/busquedas. Son de la persona; piden `user.community` y que quien llama sea una persona.
//
//	GET    /api/v1/user/saved-searches        las suyas
//	POST   /api/v1/user/saved-searches        guarda una (hasta 20)
//	DELETE /api/v1/user/saved-searches/{id}   la quita
//
// Su evolución, la meta y la muestra hacia atrás: busquedas_evolucion.go.
//
// Con un token limitado a unos proyectos solo existen las que se ciñen a ellos (searchwatch/acotado.go).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/searchwatch"
)

func (a *API) registerSavedSearches() {
	a.handle("GET /api/v1/user/saved-searches", a.need(a.savedSearchList))
	a.handle("POST /api/v1/user/saved-searches", a.need(a.savedSearchCreate))
	a.handle("DELETE /api/v1/user/saved-searches/{id}", a.need(a.savedSearchDelete))
	a.handle(evolutionRoute, a.need(a.savedSearchEvolution))
	a.handle(goalRoute, a.need(a.savedSearchGoal))
	a.handle(sampleRoute, a.need(a.savedSearchSample))
}

type savedSearchJSON struct {
	ID        string    `json:"id"`
	Query     string    `json:"query"` // las claves reconocidas van tapadas
	Regex     bool      `json:"regex"`
	Case      bool      `json:"case"`
	Word      bool      `json:"word"`
	CreatedAt time.Time `json:"created_at"`
	Off       bool      `json:"off,omitempty"` // apagada: el token con el que se guardó se revocó o venció
	// Proyectos que puedes leer con tantas coincidencias que de ellos no avisa: hay que afinar la búsqueda.
	TooMany []string `json:"too_many,omitempty"`
	Warning string   `json:"warning,omitempty"`
	URL     string   `json:"url,omitempty"` // la página web; va al crearlo
}

type savedSearchListJSON struct {
	Searches []savedSearchJSON `json:"searches"`
}

type savedSearchIn struct {
	Query string `json:"query"`
	Regex bool   `json:"regex,omitempty"`
	Case  bool   `json:"case,omitempty"`
	Word  bool   `json:"word,omitempty"`
}

func savedSearchView(x searchwatch.Search) savedSearchJSON {
	v := savedSearchJSON{ID: x.ID.String(), Query: x.Title(), Regex: x.Regex, Case: x.Case, Word: x.Word, CreatedAt: x.CreatedAt, Off: x.Off}
	if x.Paused() {
		v.Warning = "En pausa: la instalación tiene apagadas las expresiones regulares."
	}
	return v
}

func (a *API) searchWatches() *searchwatch.Service { return searchwatch.New(a.com.Pool, a.d.Q, nil) }

// crowdedSearches son los proyectos de cada búsqueda en los que no cabe, con lo que lee quien llama.
func (a *API) crowdedSearches(r *http.Request, c caller) map[uuid.UUID][]string {
	m, err := a.searchWatches().Crowded(r.Context(), c.actor, c.actor.ID)
	if err != nil {
		slog.WarnContext(r.Context(), "api: búsquedas guardadas que no caben", "error", err)
	}
	return m
}

func (v savedSearchJSON) crowded(projects []string) savedSearchJSON {
	v.TooMany = projects
	if note := searchwatch.CrowdedNote(idioma.Con(context.Background(), "es"), projects); note != "" {
		v.Warning = note
	}
	return v
}

func (a *API) savedSearchGate(w http.ResponseWriter, r *http.Request, c caller) bool {
	if c.actor.Kind == "agent" { // con el permiso o sin él: «tu token no permite» mandaría a pedir algo que no sirve
		a.au.Log(r.Context(), audit.Event{Action: audit.AccessDenied, ResourceKind: "user", ResourceID: c.actor.Handle, Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"acción": string(authz.UserCommunity), "origen": "api"}}.By(c.actor))
		fail(w, http.StatusForbidden, "people_only", "Las búsquedas de código guardadas son de personas: avisan a quien las guarda. Para buscar ahora, search_code (en jh, «buscar»).")
		return false
	}
	if !c.actor.IsHuman() || !a.d.Authz.Can(r.Context(), c.actor, authz.UserCommunity, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserCommunity, "user", c.actor.Handle)
		return false
	}
	return true
}

func (a *API) savedSearchList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.savedSearchGate(w, r, c) {
		return
	}
	list, err := a.searchWatches().For(c.actor.Token).List(r.Context(), c.actor.ID)
	if err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	out := savedSearchListJSON{Searches: make([]savedSearchJSON, 0, len(list))}
	crowded := a.crowdedSearches(r, c)
	for _, x := range list {
		v := savedSearchView(x).crowded(crowded[x.ID])
		v.Warning = said(w, v.Warning)
		out.Searches = append(out.Searches, v)
	}
	ok(w, out)
}

func (a *API) savedSearchCreate(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.savedSearchGate(w, r, c) {
		return
	}
	var in savedSearchIn
	if !readStrict(w, r, &in) {
		return
	}
	x, err := a.searchWatches().For(c.actor.Token).Add(r.Context(), c.actor.ID, searchwatch.Search{Query: in.Query, Regex: in.Regex, Case: in.Case, Word: in.Word})
	if err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	if a.t.JD != nil && a.t.SearchDB != nil {
		searchwatch.New(a.com.Pool, a.d.Q, a.t.JD).FirstPass(r.Context(), c.actor.ID, x.ID)
	}
	view := savedSearchView(x).crowded(a.crowdedSearches(r, c)[x.ID])
	view.Warning = said(w, view.Warning)
	view.URL = strings.TrimRight(a.d.BaseURL, "/") + "/ajustes/busquedas"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *API) savedSearchDelete(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.savedSearchGate(w, r, c) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.savedSearchFail(w, r, searchwatch.ErrNotFound)
		return
	}
	if err := a.searchWatches().For(c.actor.Token).Remove(r.Context(), c.actor.ID, id); err != nil {
		a.savedSearchFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var savedQuery = campoerr.Dato{Field: "query", Expected: "lo que se escribe en la búsqueda de código: texto y filtros como proyecto: o tronco:"}

func (a *API) savedSearchFail(w http.ResponseWriter, r *http.Request, err error) {
	var query *codesearch.QueryError
	var syntax *codesearch.SyntaxError
	var lang *codesearch.UnknownLangError
	switch {
	case errors.Is(err, searchwatch.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, searchwatch.ErrScope), errors.Is(err, searchwatch.ErrToken):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, searchwatch.ErrLimit), errors.Is(err, searchwatch.ErrFull):
		failConflict(w, "conflict", err)
	case errors.Is(err, searchwatch.ErrGoal):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), campoerr.Con(err, goalField))
	case errors.Is(err, searchwatch.ErrSampleFrom):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), campoerr.Con(err, sinceField))
	case errors.Is(err, searchwatch.ErrSampleScope):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, searchwatch.ErrSampling), errors.Is(err, searchwatch.ErrSampleOff), errors.Is(err, searchwatch.ErrSampleRegex):
		failConflict(w, "conflict", err)
	case errors.As(err, &query), errors.As(err, &syntax), errors.As(err, &lang), errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrQuota):
		a.failCodeSearch(w, r, campoerr.Con(err, savedQuery)) // lo que no vale aquí es `query`
	default:
		slog.ErrorContext(r.Context(), "api: búsquedas guardadas", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}
