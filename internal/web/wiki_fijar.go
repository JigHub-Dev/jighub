package web

// Fijar una página al principio del índice de la wiki y soltarla: POST /{org}/{proj}/wiki/{slug}/fijar.

import (
	"net/http"

	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) wikiPin(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.wikiForm(w, r) {
		return
	}
	slug := r.PathValue("slug")
	if md.WikiSlug(slug) != slug || slug == "" {
		s.notFound(w, r)
		return
	}
	if u == nil {
		s.toLogin(w, r)
		return
	}
	who, ok := s.wikiSigned(r)
	if !ok {
		s.toLogin(w, r)
		return
	}
	pinned := r.PostFormValue("soltar") == ""
	if err := s.wiki.Pin(r.Context(), ref.Project, who, slug, pinned); err != nil {
		s.wikiFail(w, r, err)
		return
	}
	msg := textos.IssuesDWikiFijada.T(r.Context())
	if !pinned {
		msg = textos.IssuesDWikiSuelta.T(r.Context())
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, wikiBase(ref), http.StatusSeeOther)
}
