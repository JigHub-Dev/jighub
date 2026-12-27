package vbase

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

type SitesOnKey struct{}

func sitesOn(ctx context.Context) bool {
	on, _ := ctx.Value(SitesOnKey{}).(bool)
	return on
}

// withSiteTab añade «Sitio» tras «Presentación» en los ajustes, si la instalación sirve sitios.
func withSiteTab(ctx context.Context, base string, items []ui.TabItem) []ui.TabItem {
	if !sitesOn(ctx) {
		return items
	}
	at := len(items)
	for i, it := range items {
		if it.Key == "presentacion" {
			at = i + 1
		}
	}
	out := append([]ui.TabItem{}, items[:at]...)
	out = append(out, ui.TabItem{Key: "sitio", Label: textos.CuentasConectarSitio.T(ctx), Href: base + "/ajustes/sitio"})
	return append(out, items[at:]...)
}

func withSitesAdminTab(ctx context.Context, items []ui.TabItem) []ui.TabItem {
	if !sitesOn(ctx) {
		return items
	}
	return append(items, ui.TabItem{Key: "sitios", Label: textos.ComunidadPortalSitiosPestana.T(ctx), Href: "/admin/sitios"})
}
