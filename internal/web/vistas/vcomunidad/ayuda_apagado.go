package vcomunidad

import (
	"maps"
	"slices"
)

// adding devuelve una copia de la documentación con una página más; h no tiene ninguna con su dirección.
func (h *Help) Adding(page *HelpPage) *Help {
	out := &Help{Pages: append(slices.Clone(h.Pages), page), BySlug: maps.Clone(h.BySlug), Only: h.Only, Lang: h.Lang}
	out.BySlug[page.Slug] = page
	out.Arrange()
	return out
}
