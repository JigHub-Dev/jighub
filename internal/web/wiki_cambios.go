package web

// La pantalla de cambios recientes de la wiki (internal/wiki/cambios.go).

import (
	"context"
	"net/http"

	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/wiki"
)

type wikiChangesVM struct {
	Page    Page
	Base    string
	Changes []wiki.Change
	Feed    string // vacía: el proyecto no tiene feed (wiki_feed.go)
}

func (s *Server) wikiChanges(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	changes, err := s.wiki.Changes(r.Context(), ref.Project, wikiWho(u))
	if err != nil {
		s.wikiFail(w, r, err)
		return
	}
	vm := wikiChangesVM{Base: wikiBase(ref), Changes: changes}
	if s.announceFeeds(r.Context()) {
		vm.Feed = wikiFeedHref(ref)
	}
	vm.Page = s.wikiPage(w, r, ref, u, "Cambios recientes de la wiki", Crumb{Label: "Cambios recientes"})
	s.render(w, r, http.StatusOK, wikiChangesView(vm))
}

// wikiChangesShell anuncia el feed a los lectores cuando el proyecto lo tiene.
func wikiChangesShell(ctx context.Context, vm wikiChangesVM) ui.ShellProps {
	sp := shellProps(ctx, vm.Page, "")
	if vm.Feed != "" {
		sp = withFeed(sp, vm.Feed, "Cambios de la wiki")
	}
	return sp
}
