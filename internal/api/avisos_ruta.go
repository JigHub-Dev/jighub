package api

// Las rutas que alguien sigue por la API (internal/pathwatch, docs/diseno/AVISOS-DE-RUTA.md). La misma lista que en la web.

import (
	"errors"
	"log/slog"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

type pathWatchJSON struct {
	Paths []string `json:"paths"`
}

func (a *API) pathWatches() *pathwatch.Service { return pathwatch.New(a.com.Pool, a.d.Q) }

func (a *API) pathWatchState(w http.ResponseWriter, r *http.Request, c caller, p store.Project) {
	paths, err := a.pathWatches().List(r.Context(), p.ID, c.actor.ID)
	if err != nil {
		a.pathWatchFail(w, r, err)
		return
	}
	if paths == nil {
		paths = []string{}
	}
	ok(w, pathWatchJSON{Paths: paths})
}

func (a *API) pathWatchFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pathwatch.ErrPath):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, pathwatch.ErrLimit):
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	default:
		slog.ErrorContext(r.Context(), "api: avisos de ruta", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) pathWatchGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectRead) {
		return
	}
	a.pathWatchState(w, r, c, p)
}

func (a *API) pathWatchPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectComment) {
		return
	}
	var in pathWatchJSON
	if !readJSON(w, r, &in) {
		return
	}
	var tip uint64
	if len(in.Paths) > 0 { // las rutas nuevas avisan desde aquí; quitarlas no necesita a jig
		if a.t.JD == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
			return
		}
		f, err := a.t.JD.Folders(r.Context(), p.JigdProject)
		if err != nil {
			a.pathWatchFail(w, r, err)
			return
		}
		tip = f.Tip
	}
	if err := a.pathWatches().Set(r.Context(), p.ID, c.actor.ID, in.Paths, tip); err != nil {
		a.pathWatchFail(w, r, err)
		return
	}
	a.pathWatchState(w, r, c, p)
}
