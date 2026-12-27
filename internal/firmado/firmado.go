// Package firmado dice en palabras, para la web, jh y el MCP, lo que acompaña al autor de un cambio unido desde una
// propuesta (`merged_by` y `co_authors` de la API): el autor es quien propuso y aquí van los demás. Sin dependencias, para
// que `jh` lo pueda importar.
package firmado

import "strings"

// Otros va incrustado en lo que la API da de un cambio y en lo que se lee de ella. Vacío si el cambio no vino de una
// propuesta o la unió quien la propuso y nadie más aportó.
type Otros struct {
	MergedBy  string   `json:"merged_by,omitempty"`
	CoAuthors []string `json:"co_authors,omitempty"`
}

// Aparte es lo que va al lado del autor; vacío si no hay nada que añadir.
func (c Otros) Aparte() string {
	var parts []string
	if c.MergedBy != "" {
		parts = append(parts, "unida por @"+c.MergedBy) // idioma: no
	}
	if len(c.CoAuthors) > 0 {
		parts = append(parts, "con @"+strings.Join(c.CoAuthors, ", @")) // idioma: no
	}
	return strings.Join(parts, " · ")
}

// Junto es el autor seguido de lo que va a su lado.
func (c Otros) Junto(author string) string {
	if aparte := c.Aparte(); aparte != "" {
		return author + " (" + aparte + ")"
	}
	return author
}
