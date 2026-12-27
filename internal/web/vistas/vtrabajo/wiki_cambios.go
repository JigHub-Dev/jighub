package vtrabajo

import (
	"context"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiChangesVM struct {
	Page    vbase.Page
	Base    string
	Changes []wiki.Change
	Feed    string // vacía: el proyecto no tiene feed (wiki_feed.go)
}

// wikiChangesShell anuncia el feed a los lectores cuando el proyecto lo tiene.
func wikiChangesShell(ctx context.Context, vm WikiChangesVM) ui.ShellProps {
	sp := vbase.ShellProps(ctx, vm.Page, "")
	if vm.Feed != "" {
		sp = vbase.WithFeed(sp, vm.Feed, textos.IssuesDWikiCambios.T(ctx))
	}
	return sp
}
