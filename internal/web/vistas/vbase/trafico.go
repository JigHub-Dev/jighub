package vbase

import (
	"jighub/internal/web/ui"
	"slices"
)

// navTraffic añade «Tráfico» junto a «Estadísticas».
func navTraffic(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "enjambre" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "trafico", Label: "Tráfico", Icon: "activity", Href: base + "/trafico"})
		}
	}
	return sections
}
