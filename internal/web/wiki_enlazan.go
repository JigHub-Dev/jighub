package web

// La pantalla «Qué enlaza aquí» de una página de la wiki (internal/wiki/enlazan.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func (s *Server) wikiBacklinks(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	links, err := s.wiki.Backlinks(r.Context(), ref.Project, wikiWho(u), r.PathValue("slug"), wikiBase(ref))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	access, err := s.wiki.Access(r.Context(), ref.Project, wikiWho(u))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiBacklinksVM{Base: wikiBase(ref), Links: links, Edit: access.Edit}
	vm.Page = s.wikiPage(w, r, ref, u, textos.IssuesDWikiQueEnlazaA.T(r.Context(), links.Page.Title),
		vbase.Crumb{Label: links.Page.Title, Href: vtrabajo.WikiPageHref(vm.Base, links.Page.Slug)}, vbase.Crumb{Label: textos.IssuesDWikiQueEnlaza.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.WikiBacklinksView(vm))
}
