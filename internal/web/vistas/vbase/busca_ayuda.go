package vbase

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// helpWantedTitle es helpWantedTitleIn para quien no dice el idioma.
func helpWantedTitle(n int) string {
	return helpWantedTitleIn(idioma.Con(context.Background(), "es"), n)
}

func helpWantedTitleIn(ctx context.Context, n int) string {
	return textos.CodigoBuscaHelpWanted.T(ctx, n)
}
