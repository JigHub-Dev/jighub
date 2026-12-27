package web

// Búsquedas de código guardadas (internal/searchwatch, docs/diseno/BUSQUEDAS-GUARDADAS.md): se guardan desde /buscar/codigo y se
// ven y quitan en /ajustes/busquedas.

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/searchwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /ajustes/busquedas", s.acct(s.savedSearches))
		g.HandleFunc("POST /ajustes/busquedas", s.acct(s.savedSearchAdd))
		g.HandleFunc("POST /ajustes/busquedas/{id}/borrar", s.acct(s.savedSearchDelete))
		g.HandleFunc("GET /ajustes/busquedas/{id}", s.acct(s.savedSearchEvolution)) // busquedas_evolucion.go
		g.HandleFunc("GET /ajustes/busquedas/{id}/evolucion.csv", s.acct(s.savedSearchCSV))
		g.HandleFunc("POST /ajustes/busquedas/{id}/meta", s.acct(s.savedSearchGoal))
		g.HandleFunc("POST /ajustes/busquedas/{id}/muestra", s.acct(s.savedSearchSample))
	})
}

func (s *Server) searchWatches() *searchwatch.Service { return searchwatch.New(s.pool, s.q, s.jd) }

func savedSearchRows(ctx context.Context, list []searchwatch.Search, crowded map[uuid.UUID][]string) []vbase.SavedSearchRow {
	out := make([]vbase.SavedSearchRow, 0, len(list))
	for _, x := range list {
		vm := vcodigo.GlobalCodeVM{Regex: x.Regex, Case: x.Case, Word: x.Word}
		row := vbase.SavedSearchRow{ID: x.ID.String(), Title: x.Title(), Href: "/buscar/codigo?" + vm.Params(x.Query).Encode()}
		if href := trunkSearchHref(vm, x.Query); href != "" { // la búsqueda global solo mira principal
			row.Href = href
		}
		if x.Title() != x.Query { // una clave no viaja en un enlace
			row.Href = ""
		}
		if x.Regex {
			row.Note = textos.CodigoBuscaNoteRegex.T(ctx)
			if x.Paused() {
				row.Note = textos.CodigoBuscaNoteRegexOff.T(ctx)
			}
		}
		if x.Case {
			row.Note = joinNote(row.Note, textos.CodigoBuscaNoteCase.T(ctx))
		}
		if x.Word {
			row.Note = joinNote(row.Note, textos.CodigoBuscaNoteWord.T(ctx))
		}
		if x.Off {
			row.Note = joinNote(row.Note, textos.CodigoBuscaNoteOff.T(ctx))
		}
		row.Warning = searchwatch.CrowdedNote(ctx, crowded[x.ID])
		out = append(out, row)
	}
	return out
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + " · " + b
}

func (s *Server) savedSearches(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	crowded, err := s.searchWatches().Crowded(r.Context(), authz.ActorOf(u), u.ID)
	if err != nil {
		s.logErr(r, err) // la lista se enseña igual
	}
	list, err := s.searchWatches().List(r.Context(), u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoBuscaCannotReadSaved.T(r.Context()), textos.CodigoBuscaReloadShortly.T(r.Context()))
		return
	}
	vm := vbase.SavedSearchesVMV{Rows: savedSearchRows(r.Context(), list, crowded), Max: searchwatch.MaxPerUser,
		Page: s.liteUser(w, r, &u, "inicio", textos.CodigoBuscaSavedSearches.T(r.Context()), vbase.Crumb{Label: textos.ComunBuscar.T(r.Context()), Href: "/buscar"}, vbase.Crumb{Label: textos.CodigoBuscaSaved.T(r.Context())})}
	s.render(w, r, http.StatusOK, vbase.SavedSearchesView(vm))
}

func (s *Server) savedSearchAdd(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoBuscaBadForm.T(r.Context()), textos.CodigoBuscaReloadRetry.T(r.Context()))
		return
	}
	f := r.PostForm
	saved, err := s.searchWatches().Add(r.Context(), u.ID,
		searchwatch.Search{Query: f.Get("q"), Regex: f.Get("re") == "1", Case: f.Get("may") == "1", Word: f.Get("pal") == "1"})
	var query *codesearch.QueryError
	var syntax *codesearch.SyntaxError
	var lang *codesearch.UnknownLangError
	ctx := r.Context()
	switch {
	case errors.Is(err, searchwatch.ErrLimit), errors.Is(err, searchwatch.ErrFull):
		s.fail(w, r, http.StatusTooManyRequests, textos.CodigoBuscaNotPossible.T(ctx), searchwatch.Mensaje(ctx, err))
		return
	case errors.Is(err, searchwatch.ErrPerson):
		s.fail(w, r, http.StatusForbidden, textos.CodigoBuscaNotPossible.T(ctx), searchwatch.Mensaje(ctx, err))
		return
	case errors.As(err, &query), errors.As(err, &syntax), errors.As(err, &lang):
		s.fail(w, r, http.StatusUnprocessableEntity, textos.CodigoBuscaBadSearch.T(ctx), codesearch.Mensaje(ctx, err))
		return
	case errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrQuota):
		if errors.Is(err, codesearch.ErrBusy) {
			w.Header().Set("Retry-After", "5")
		}
		s.fail(w, r, http.StatusTooManyRequests, textos.CodigoBuscaNotSavedNow.T(ctx), codesearch.Mensaje(ctx, err))
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoBuscaNotSaved.T(ctx), textos.CodigoBuscaRetryShortly.T(ctx))
		return
	}
	said := textos.CodigoBuscaSavedNotify.T(ctx)
	if s.jd != nil {
		s.searchWatches().FirstPass(r.Context(), u.ID, saved.ID)
		crowded, err := s.searchWatches().Crowded(r.Context(), authz.ActorOf(u), u.ID)
		if err != nil {
			s.logErr(r, err)
		}
		if note := searchwatch.CrowdedNote(r.Context(), crowded[saved.ID]); note != "" {
			said = textos.CodigoBuscaSavedWith.T(ctx, note)
		}
	}
	s.avisoSet(w, "ok", said)
	http.Redirect(w, r, "/ajustes/busquedas", http.StatusSeeOther)
}

func (s *Server) savedSearchDelete(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil {
		err = s.searchWatches().Remove(r.Context(), u.ID, id)
	} else {
		err = searchwatch.ErrNotFound
	}
	switch {
	case errors.Is(err, searchwatch.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, textos.CodigoBuscaNotFoundHead.T(r.Context()), searchwatch.Mensaje(r.Context(), err))
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoBuscaNotRemoved.T(r.Context()), textos.CodigoBuscaRetryShortly.T(r.Context()))
		return
	}
	s.avisoSet(w, "ok", textos.CodigoBuscaRemoved.T(r.Context()))
	http.Redirect(w, r, "/ajustes/busquedas", http.StatusSeeOther)
}
