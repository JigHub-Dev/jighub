package vcodigo

import (
	"context"

	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// movedTitle es lo que dice el signo de una línea movida.
func movedTitle(ctx context.Context, by uint64, from string) string {
	return textos.RevisionCompararMovidasTitulo.T(ctx, vbase.At(by), from)
}
