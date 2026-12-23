package web

// El menú y el pie propios de una wiki: dos páginas con nombre reservado por costumbre. «Barra lateral» sale como menú de
// navegación encima de las demás páginas y «Pie de página», debajo. «sidebar» y «footer» son los nombres con que llegan de
// otras wikis. Son páginas como las otras: se editan, tienen historia y se ocultan igual.

import (
	"context"
	"slices"

	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
	"jighub/internal/wiki"
)

var (
	wikiMenuSlugs   = []string{"barra-lateral", "sidebar"}
	wikiFooterSlugs = []string{"pie-de-pagina", "footer"}
)

// wikiExtraOf es la primera de slugs que quien mira puede leer. No se enseña sobre sí misma ni oculta, y si falla la lectura
// falta el adorno, no la página.
func (s *Server) wikiExtraOf(ctx context.Context, ref vbase.ProjectRef, who wiki.Who, current, prefix string, slugs []string) vtrabajo.WikiExtra {
	have, err := s.wiki.Slugs(ctx, ref.Project, who)
	if err != nil {
		return vtrabajo.WikiExtra{}
	}
	slug := wikiExtraSlug(have, slugs)
	if slug == "" || slug == current {
		return vtrabajo.WikiExtra{}
	}
	doc, moved, err := s.wiki.Get(ctx, ref.Project, who, slug)
	if err != nil || moved != "" || doc.Hidden {
		return vtrabajo.WikiExtra{}
	}
	html, err := s.wikiRender(ctx, ref, who, doc.Body, prefix, false)
	if err != nil {
		return vtrabajo.WikiExtra{}
	}
	return vtrabajo.WikiExtra{Slug: slug, HTML: html}
}

// wikiExtraSlug es el primero de wanted que está entre have, que va ordenado.
func wikiExtraSlug(have, wanted []string) string {
	for _, w := range wanted {
		if _, ok := slices.BinarySearch(have, w); ok {
			return w
		}
	}
	return ""
}
