package vbase

import (
	"slices"

	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// navSecrets añade «Claves» bajo Seguridad: a quien mantiene el proyecto y a quien ya está en la página.
func navSecrets(sections []ui.NavSection, base string) []ui.NavSection {
	for i := range sections {
		if sections[i].Key == "seguridad" {
			sections[i].Sub = append(slices.Clone(sections[i].Sub), ui.NavItem{Key: "claves", Label: textos.BarraClaves, Icon: "key-round", Href: base + "/claves"})
		}
	}
	return sections
}
