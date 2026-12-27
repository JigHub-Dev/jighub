package vtrabajo

import (
	"context"

	"jighub/internal/community"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// pollInput es la casilla con que se vota: una opción o varias.
func pollInput(multiple bool) string {
	if multiple {
		return "checkbox"
	}
	return "radio"
}

// CatAdminRow es una categoría en la pantalla de ajustes.
type CatAdminRow struct {
	Slug, Name, Help, Kind, KindLabel string
	Default, Archived, First, Last    bool
	Discussions                       int
}

// DiscussionCategoriesVM es la pantalla «Discusiones» de los ajustes del proyecto.
type DiscussionCategoriesVM struct {
	vbase.ProjectSettingsVM
	Rows  []CatAdminRow
	Max   int
	Kinds []CatKindOpt
	Quiet community.Inactivity // cierre por falta de actividad; Days 0: apagado
}

// CatKindOpt es un tipo de categoría que se puede elegir al crear.
type CatKindOpt struct{ Value, Label string }

// discussionShell es el shell de la lista: en un proyecto público enlaza el feed Atom para los lectores de feeds.
func discussionShell(ctx context.Context, vm DiscussionsVM) ui.ShellProps {
	sp := vbase.ShellProps(ctx, vm.Page, "")
	if vm.FeedHref != "" {
		sp = vbase.WithFeed(sp, vm.FeedHref, textos.IssuesDDiscDe.T(ctx, vm.Ref.Org.Slug+"/"+vm.Ref.Project.Slug))
	}
	return sp
}
