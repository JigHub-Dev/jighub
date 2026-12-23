package web

// La pantalla «Qué enlaza aquí» de una página de la wiki (internal/wiki/enlazan.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/wiki"
)

type wikiBacklinksVM struct {
	Page  Page
	Base  string
	Links wiki.Backlinks
	Edit  bool // quien mira puede actualizar los enlaces
}

func (s *Server) wikiBacklinks(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	vm := wikiBacklinksVM{Base: wikiBase(ref), Links: links, Edit: access.Edit}
	vm.Page = s.wikiPage(w, r, ref, u, "Qué enlaza a "+links.Page.Title,
		Crumb{Label: links.Page.Title, Href: wikiPageHref(vm.Base, links.Page.Slug)}, Crumb{Label: "Qué enlaza aquí"})
	s.render(w, r, http.StatusOK, wikiBacklinksView(vm))
}
