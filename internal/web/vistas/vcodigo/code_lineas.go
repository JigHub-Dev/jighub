package vcodigo

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// LineQuoteVM es el dato del trozo citado.
type LineQuoteVM struct {
	Name, Path, Href string
	Ref              string // «@12», o «tronco@12»
	From, To         int    // las que se enseñan
	More             int    // líneas pedidas que no caben
	Rows             []QuoteRow
}

// QuoteRow es una línea citada; HTML ya va escapado.
type QuoteRow struct {
	N    int
	HTML string
}

// Span es «línea 3» o «líneas 3 a 9» en español; la web usa SpanIn.
func (vm LineQuoteVM) Span() string {
	return vm.SpanIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// SpanIn es Span en el idioma de ctx.
func (vm LineQuoteVM) SpanIn(ctx context.Context) string {
	if vm.From == vm.To {
		return textos.CodigoVerLineaNum.T(ctx, vm.From)
	}
	return textos.CodigoVerLineasTramo.T(ctx, vm.From, vm.To)
}
