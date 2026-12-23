package web

// La pantalla de los enlaces rotos de la wiki (internal/wiki/enlaces.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/wiki"
)

type wikiLinksVM struct {
	Page   Page
	Base   string
	Report wiki.LinkReport
	Edit   bool
}

func (s *Server) wikiLinks(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, who := r.Context(), wikiWho(u)
	access, err := s.wiki.Access(ctx, ref.Project, who)
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	report, err := s.wiki.BrokenLinks(ctx, ref.Project, who, wikiBase(ref))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := wikiLinksVM{Base: wikiBase(ref), Report: report, Edit: access.Edit}
	vm.Page = s.wikiPage(w, r, ref, u, "Enlaces rotos", Crumb{Label: "Enlaces rotos"})
	s.render(w, r, http.StatusOK, wikiLinksView(vm))
}
