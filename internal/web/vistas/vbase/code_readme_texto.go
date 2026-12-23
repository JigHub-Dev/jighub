package vbase

import (
	"jighub/internal/marcado"
)

// isMarkup dice si la ruta es un reStructuredText, un AsciiDoc o un Org, que se pintan pasados a Markdown.
func IsMarkup(p string) bool { return marcado.Converter(p) != nil }
