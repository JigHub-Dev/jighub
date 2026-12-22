package issues

import (
	"context"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// KeepBeforeModeration es keepBeforeModeration para las propuestas (proposals/purga.go): la regla de qué títulos anteriores
// guarda la moderación es la misma.
func KeepBeforeModeration(ctx context.Context, kept map[string]bool, events []store.ConvEvent, own conv.Owners) error {
	return keepBeforeModeration(ctx, kept, events, own)
}

// FirstTitle es firstSeen para las propuestas: la petición de dos personas se anota con el primer cambio donde aparece el título.
func FirstTitle(events []store.ConvEvent, title string) (int64, string, error) {
	return firstSeen(events, title)
}
