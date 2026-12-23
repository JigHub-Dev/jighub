package vbase

import (
	"jighub/internal/web/ui"
	"slices"
)

// withPushTab añade la pestaña «Envío a git» detrás de «Entornos» donde hay envío.
func withPushTab(vm ProjectSettingsVM, tabs []ui.TabItem) []ui.TabItem {
	if !vm.CanPush {
		return tabs
	}
	at := len(tabs)
	for i, t := range tabs {
		if t.Key == "entornos" {
			at = i + 1
		}
	}
	return slices.Insert(tabs, at, ui.TabItem{Key: "envio", Label: "Envío a git", Href: vm.Ref.Base() + "/ajustes/envio"})
}
