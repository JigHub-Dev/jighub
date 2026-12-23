package web

// «En esta página»: los apartados de una página larga de la wiki (md/apartados.go, lo mismo que da la API).

import "jighub/internal/md"

type wikiHeading = md.PageSection

// wikiIndexOf da el índice de una página con tres apartados o más.
func wikiIndexOf(doc string) []wikiHeading { return md.PageSections(doc) }
