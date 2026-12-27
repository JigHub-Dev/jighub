package vbase

import (
	"context"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// issuesOn dice si la página puede enlazar a los issues del proyecto en que está.
func IssuesOn(p Page) bool { return p.Proj == nil || !p.Proj.Project.IssuesOff }

func DiscussionsOn(p Page) bool { return p.Proj != nil && p.Proj.Project.DiscussionsOn }

// readOnlyNotice es el aviso fijo de una pantalla de una sección en solo lectura; vacío si no lo está.
func readOnlyNotice(ctx context.Context, p store.Project, active string) string {
	sec := secciones.Section(active)
	if !secciones.ReadOnly(p, sec) {
		return ""
	}
	return sec.ReadOnlyTextIn(ctx)
}

// settingsTabsFor quita de las pestañas de ajustes las de secciones apagadas.
func settingsTabsFor(p store.Project, items []ui.TabItem) []ui.TabItem {
	out := make([]ui.TabItem, 0, len(items))
	for _, it := range items {
		if (it.Key == "discusiones" && !p.DiscussionsOn) || (it.Key == "preguntas" && p.IssuesOff) {
			continue
		}
		out = append(out, it)
	}
	return out
}
