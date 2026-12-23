package web

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Las búsquedas guardadas (internal/issues/vistas.go) de /issues, de discusiones y de proyectos: se guarda la que se está
// mirando, queda a un clic junto a su caja y se borra desde la misma página. Son de la cuenta. El campo `de` del formulario
// dice de qué clase es.

// SavedSearchesVM son las guardadas de una clase junto a su caja.
type SavedSearchesVM struct {
	Kind    string // vacío: nada que pintar (sin sesión)
	Current string // lo que se guardaría ahora; vacío: no hay búsqueda
	Views   []issues.View
}

// savedViewsBar lee las de u para esa clase. Sin sesión no hay; si no se pueden leer, la pantalla sirve sin ellas.
func (s *Server) savedViewsBar(r *http.Request, u *store.User, kind, current string) SavedSearchesVM {
	if u == nil || s.issues == nil {
		return SavedSearchesVM{}
	}
	views, err := s.issues.ViewsOf(r.Context(), u.ID, kind)
	if err != nil {
		s.logErr(r, err)
	}
	return SavedSearchesVM{Kind: kind, Current: current, Views: views}
}

// savedSearchHref es la dirección donde se corre una búsqueda guardada. Las de discusiones de un proyecto (proyecto:org/nombre)
// y las de una organización (org:) van a su lista, que mira también lo privado.
func savedSearchHref(kind, search string) string {
	switch kind {
	case issues.ViewProjects:
		return issuesHref("/", search)
	case issues.ViewDiscussions:
		if f, err := codesearch.ParseDiscussionQuery(search); err == nil {
			if org, project, one := discProjectOf(f); one { // la de un proyecto vuelve a su lista
				return issuesHref("/"+url.PathEscape(org)+"/"+url.PathEscape(project)+"/discusiones", search)
			}
			if f.Org != "" {
				return issuesHref("/orgs/"+url.PathEscape(f.Org)+"/todas-las-discusiones", search)
			}
		}
		return "/buscar?" + url.Values{"tipo": {"discusiones"}, "q": {search}}.Encode()
	}
	if search == "" {
		return "/issues"
	}
	return issuesHref("/issues", search)
}

// savedKind es la clase que manda el formulario.
func savedKind(r *http.Request) string {
	if k := r.FormValue("de"); issues.ValidViewKind(k) {
		return k
	}
	return issues.ViewIssues
}

// savedViewFlash es el aviso de cada error que se le puede decir a quien guarda.
func savedViewFlash(err error) string {
	switch {
	case errors.Is(err, issues.ErrViewTaken):
		return "vista-repetida"
	case errors.Is(err, issues.ErrViewLimit):
		return "vista-limite"
	case errors.Is(err, issues.ErrFilterName):
		return "vista-nombre"
	case errors.Is(err, issues.ErrFilterSearch), errors.Is(err, issues.ErrFilterTerms):
		return "vista-busqueda"
	}
	return ""
}

// savedViewActive es la guardada que coincide con la búsqueda que se mira (ya en forma canónica).
func savedViewActive(views []issues.View, qtext string) (issues.View, bool) {
	for _, v := range views {
		if v.Search == qtext {
			return v, true
		}
	}
	return issues.View{}, false
}

func (s *Server) issueViewSave(w http.ResponseWriter, r *http.Request, u store.User) {
	search, kind := r.FormValue("q"), savedKind(r)
	code := "vista-ok"
	var err error
	if kind == issues.ViewDiscussions { // un filtro que no existe no se guarda
		if _, parse := codesearch.ParseDiscussionQuery(search); parse != nil {
			err = issues.ErrFilterSearch
		}
	}
	if err == nil {
		_, err = s.issues.CreateViewOf(r.Context(), u.ID, kind, r.FormValue("nombre"), search)
	}
	if err != nil {
		if code = savedViewFlash(err); code == "" {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar la búsqueda", err.Error())
			return
		}
	}
	s.setFlash(w, code)
	http.Redirect(w, r, savedSearchHref(kind, search), http.StatusSeeOther)
}

func (s *Server) issueViewRemove(w http.ResponseWriter, r *http.Request, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	switch err := s.issues.DeleteView(r.Context(), u.ID, id); {
	case errors.Is(err, issues.ErrView):
		s.notFound(w, r)
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos borrar la búsqueda", err.Error())
		return
	}
	s.setFlash(w, "vista-borrada")
	to := "/issues"
	if search := r.FormValue("q"); search != "" {
		to = savedSearchHref(savedKind(r), search)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
