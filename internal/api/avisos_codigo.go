package api

// Las funciones y líneas que alguien sigue por la API (internal/pathwatch, docs/diseno/AVISOS-DE-CODIGO.md).

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/pathwatch"
)

type codeWatchIn struct {
	Path string `json:"path"`
	// Symbol es una función o un tipo («nombre» o «Tipo.nombre»); sin él se siguen las líneas.
	Symbol   string `json:"symbol,omitempty"`
	FromLine int    `json:"from_line,omitempty"`
	ToLine   int    `json:"to_line,omitempty"`
	// WithUsers: que el aviso diga quién la usa. Solo con symbol.
	WithUsers bool `json:"with_users,omitempty"`
}

type codeWatchJSON struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Symbol   string `json:"symbol,omitempty"`
	FromLine int    `json:"from_line"`
	ToLine   int    `json:"to_line"`
	// WholeFile: ya no se pudo seguir y avisa cualquier cambio del archivo.
	WholeFile bool `json:"whole_file,omitempty"`
	WithUsers bool `json:"with_users,omitempty"`
}

type codeWatchListJSON struct {
	Watches []codeWatchJSON `json:"watches"`
}

func codeWatchOf(c pathwatch.Code) codeWatchJSON {
	return codeWatchJSON{ID: c.ID.String(), Path: c.Path, Symbol: c.Symbol, FromLine: c.From, ToLine: c.To, WholeFile: c.Lost, WithUsers: c.Users}
}

func (a *API) codeWatches() *pathwatch.CodeService {
	return pathwatch.NewCode(a.com.Pool, a.d.Q, a.t.JD)
}

func (a *API) codeWatchFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pathwatch.ErrSpec), errors.Is(err, pathwatch.ErrNotThere), errors.Is(err, pathwatch.ErrAmbiguous), errors.Is(err, pathwatch.ErrAnalyze), errors.Is(err, pathwatch.ErrUsers):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, pathwatch.ErrNoCode):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, pathwatch.ErrCodeLimit):
		failCapped(w, http.StatusTooManyRequests, "rate_limited", err)
	default:
		a.pathWatchFail(w, r, err)
	}
}

func (a *API) codeWatchList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectRead) {
		return
	}
	list, err := a.codeWatches().List(r.Context(), p.ID, c.actor.ID)
	if err != nil {
		a.codeWatchFail(w, r, err)
		return
	}
	out := codeWatchListJSON{Watches: []codeWatchJSON{}}
	for _, x := range list {
		out.Watches = append(out.Watches, codeWatchOf(x))
	}
	ok(w, out)
}

func (a *API) codeWatchAdd(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectComment) {
		return
	}
	var in codeWatchIn
	if !readJSON(w, r, &in) {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	f, err := a.t.JD.Folders(r.Context(), p.JigdProject)
	if err != nil {
		a.codeWatchFail(w, r, err)
		return
	}
	got, err := a.codeWatches().Add(r.Context(), p, c.actor.ID,
		pathwatch.CodeSpec{Path: in.Path, Symbol: in.Symbol, From: in.FromLine, To: in.ToLine, Users: in.WithUsers}, f.Tip)
	if err != nil {
		a.codeWatchFail(w, r, err)
		return
	}
	created(w, codeWatchOf(got))
}

func (a *API) codeWatchDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.avisosFor(w, r, c)
	if !good || !a.watcher(w, r, c, p, authz.ProjectComment) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	removed := false
	if err == nil {
		if removed, err = a.codeWatches().Remove(r.Context(), p.ID, c.actor.ID, id); err != nil {
			a.codeWatchFail(w, r, err)
			return
		}
	}
	if !removed {
		fail(w, http.StatusNotFound, "not_found", "No sigues eso.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
