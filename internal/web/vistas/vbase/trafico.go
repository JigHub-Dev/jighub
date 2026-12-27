package vbase

import (
	"slices"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// navTraffic añade «Tráfico» junto a «Estadísticas».
func navTraffic(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "enjambre" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "trafico", Label: textos.BarraTrafico, Icon: "activity", Href: base + "/trafico"})
		}
	}
	return sections
}
