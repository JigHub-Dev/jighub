package vbase

import (
	"jighub/internal/web/ui"
	"slices"
)

// navSecrets añade «Claves» bajo Seguridad: a quien mantiene el proyecto y a quien ya está en la página.
func navSecrets(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "seguridad" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "claves", Label: "Claves", Icon: "key-round", Href: base + "/claves"})
		}
	}
	return sections
}
