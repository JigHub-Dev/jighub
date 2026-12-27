package vrevision

import (
	"context"
	"strings"

	"jighub/internal/estadisticas"
	"jighub/internal/idioma"
	"jighub/internal/web/vistas/vbase"
)

// SuitsVM es «qué agente conviene»: lo de internal/estadisticas, o que no se pudo leer.
type SuitsVM struct {
	estadisticas.EnPie
	Unread bool
}

func lastingShare(p estadisticas.PlazoPie) int {
	if p.Medidos == 0 {
		return 0
	}
	return p.EnPie * 100 / p.Medidos
}

func suitsTokens(ctx context.Context, n int64) string {
	s := vbase.TokenCount(n)
	if idioma.Actual(ctx) == idioma.ES {
		return s
	}
	return strings.ReplaceAll(s, ".", ",")
}
