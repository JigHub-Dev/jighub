package web

// «En esta página»: los apartados de una página larga de la wiki (md/apartados.go, lo mismo que da la API).

import (
	"jighub/internal/md"
	"jighub/internal/web/vistas/vtrabajo"
)

// wikiIndexOf da el índice de una página con tres apartados o más.
func wikiIndexOf(doc string) []vtrabajo.WikiHeading { return md.PageSections(doc) }
