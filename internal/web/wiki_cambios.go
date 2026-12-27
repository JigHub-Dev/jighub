package web

// La pantalla de cambios recientes de la wiki (internal/wiki/cambios.go).

import (
	"net/http"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func (s *Server) wikiChanges(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	changes, err := s.wiki.Changes(r.Context(), ref.Project, wikiWho(u))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := vtrabajo.WikiChangesVM{Base: wikiBase(ref), Changes: changes}
	if s.announceFeeds(r.Context()) {
		vm.Feed = wikiFeedHref(ref)
	}
	vm.Page = s.wikiPage(w, r, ref, u, textos.IssuesDWikiRecientesWiki.T(r.Context()), vbase.Crumb{Label: textos.IssuesDWikiRecientes.T(r.Context())})
	s.render(w, r, http.StatusOK, vtrabajo.WikiChangesView(vm))
}
