package web

// La pantalla de los enlaces rotos de la wiki (internal/wiki/enlaces.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func (s *Server) wikiLinks(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	vm := vtrabajo.WikiLinksVM{Base: wikiBase(ref), Report: report, Edit: access.Edit}
	vm.Page = s.wikiPage(w, r, ref, u, textos.IssuesDWikiRotos.T(r.Context()), vbase.Crumb{Label: textos.IssuesDWikiRotos.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.WikiLinksView(vm))
}
