package web

// Búsquedas de código guardadas (internal/searchwatch, docs/diseno/BUSQUEDAS-GUARDADAS.md): se guardan desde /buscar/codigo y se
// ven y quitan en /ajustes/busquedas.

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/searchwatch"
	"jighub/internal/store"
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

type savedSearchesVM struct {
	Page
	Rows []savedSearchRow
	Max  int
}

type savedSearchRow struct {
	ID, Title, Href, Note, Warning string
}

func (s *Server) searchWatches() *searchwatch.Service { return searchwatch.New(s.pool, s.q, s.jd) }

func savedSearchRows(list []searchwatch.Search, crowded map[uuid.UUID][]string) []savedSearchRow {
	out := make([]savedSearchRow, 0, len(list))
	for _, x := range list {
		vm := GlobalCodeVM{Regex: x.Regex, Case: x.Case, Word: x.Word}
		row := savedSearchRow{ID: x.ID.String(), Title: x.Title(), Href: "/buscar/codigo?" + vm.params(x.Query).Encode()}
		if href := trunkSearchHref(vm, x.Query); href != "" { // la búsqueda global solo mira principal
			row.Href = href
		}
		if x.Title() != x.Query { // una clave no viaja en un enlace
			row.Href = ""
		}
		if x.Regex {
			row.Note = "expresión regular"
			if x.Paused() {
				row.Note = "expresión regular: ahora no se mira, esta instalación las tiene apagadas"
			}
		}
		if x.Case {
			row.Note = joinNote(row.Note, "distingue mayúsculas")
		}
		if x.Word {
			row.Note = joinNote(row.Note, "palabra completa")
		}
		if x.Off {
			row.Note = joinNote(row.Note, "apagada: el token con el que se guardó ya no vale; guárdala otra vez")
		}
		row.Warning = searchwatch.CrowdedNote(crowded[x.ID])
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
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer tus búsquedas", "Vuelve a cargar en unos segundos.")
		return
	}
	vm := savedSearchesVM{Rows: savedSearchRows(list, crowded), Max: searchwatch.MaxPerUser,
		Page: s.liteUser(w, r, &u, "inicio", "Búsquedas guardadas", Crumb{Label: "Buscar", Href: "/buscar"}, Crumb{Label: "Guardadas"})}
	s.render(w, r, http.StatusOK, savedSearchesView(vm))
}

func (s *Server) savedSearchAdd(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	f := r.PostForm
	saved, err := s.searchWatches().Add(r.Context(), u.ID,
		searchwatch.Search{Query: f.Get("q"), Regex: f.Get("re") == "1", Case: f.Get("may") == "1", Word: f.Get("pal") == "1"})
	var query *codesearch.QueryError
	var syntax *codesearch.SyntaxError
	var lang *codesearch.UnknownLangError
	switch {
	case errors.Is(err, searchwatch.ErrLimit), errors.Is(err, searchwatch.ErrFull):
		s.fail(w, r, http.StatusTooManyRequests, "No se puede", err.Error())
		return
	case errors.Is(err, searchwatch.ErrPerson):
		s.fail(w, r, http.StatusForbidden, "No se puede", err.Error())
		return
	case errors.As(err, &query):
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa búsqueda no vale", query.Reason)
		return
	case errors.As(err, &syntax):
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa búsqueda no vale", syntax.Reason)
		return
	case errors.As(err, &lang):
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa búsqueda no vale", lang.Error())
		return
	case errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrQuota):
		if errors.Is(err, codesearch.ErrBusy) {
			w.Header().Set("Retry-After", "5")
		}
		s.fail(w, r, http.StatusTooManyRequests, "No se pudo guardar ahora", err.Error())
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo guardar", "Vuelve a intentarlo en unos segundos.")
		return
	}
	said := "Guardada. Te avisaremos de lo que aparezca desde ahora."
	if s.jd != nil {
		s.searchWatches().FirstPass(r.Context(), u.ID, saved.ID)
		crowded, err := s.searchWatches().Crowded(r.Context(), authz.ActorOf(u), u.ID)
		if err != nil {
			s.logErr(r, err)
		}
		if note := searchwatch.CrowdedNote(crowded[saved.ID]); note != "" {
			said = "Guardada. " + note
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
		s.fail(w, r, http.StatusNotFound, "No existe", err.Error())
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo quitar", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.avisoSet(w, "ok", "Quitada.")
	http.Redirect(w, r, "/ajustes/busquedas", http.StatusSeeOther)
}
