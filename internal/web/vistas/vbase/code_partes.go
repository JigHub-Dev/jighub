package vbase

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// PartsVM es por dónde va quien lee un archivo grande por partes.
type PartsVM struct {
	N, Count   int
	From, To   int    // líneas que se ven; 0 si esta parte no tiene ninguna
	Prev, Next string // direcciones; vacías en los extremos
	Action     string // la vista del archivo, para «Ir a la línea»
	Cut        bool   // una línea de más de dos partes, o demasiadas líneas: no se ve entera
}

// label dice qué parte es y qué líneas trae.
func (p PartsVM) Label(ctx context.Context) string {
	out := textos.EnjambreAgentesParte.T(ctx, p.N, p.Count)
	if p.To == 0 {
		return textos.EnjambreAgentesParteLarga.T(ctx, out)
	}
	number := Thousands
	if idioma.Actual(ctx) != idioma.ES {
		number = func(n int) string { return idioma.Numero(ctx, n) }
	}
	return textos.EnjambreAgentesParteLineas.T(ctx, out, number(p.From), number(p.To))
}
