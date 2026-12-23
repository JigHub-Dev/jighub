package vbase

import (
	"context"
	"jighub/internal/web/ui"
	"slices"
)

type CtxFreeze struct{}

// freezeNav son las pantallas donde se avisa: las del código, el tronco y las propuestas.
var freezeNav = []string{"inicio", "codigo", "tronco", "troncos", "versiones", "cola", "propuestas", "aprobaciones"}

func freezeBanner(ctx context.Context, active string) *ui.Banner {
	read, ok := ctx.Value(CtxFreeze{}).(func(context.Context) *ui.Banner)
	if !ok || !slices.Contains(freezeNav, active) {
		return nil
	}
	return read(ctx)
}
