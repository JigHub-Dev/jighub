// Package firmado dice en palabras, para la web, jh y el MCP, lo que acompaña al autor de un cambio unido desde una
// propuesta (`merged_by` y `co_authors` de la API): el autor es quien propuso y aquí van los demás. Sin dependencias, para
// que `jh` lo pueda importar.
package firmado

import (
	"regexp"
	"strconv"
	"strings"
)

// unidoRE es el motivo de un cambio unido desde una propuesta con su título ya puesto delante (autoria.Titular).
var unidoRE = regexp.MustCompile(`^(.+) · Unir \[jh-[0-9a-f]{12}\] \(propuesta #([1-9][0-9]{0,8}) de @[^ ,()]+, unida por @[^ ,()]+\)(?: \(injerto de [^()]*\))*$`)

// Unido separa ese motivo en el título y el número de la propuesta. Lo que no tiene exactamente esa forma no se toca.
func Unido(motivo string) (titulo string, propuesta int, ok bool) {
	m := unidoRE.FindStringSubmatch(motivo)
	if m == nil {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	return m[1], n, err == nil
}

// Corto es el motivo como lo lista `jh`: de un cambio unido, el título y de qué propuesta viene. de es la frase que va antes del
// número, en el idioma de quien lee.
func Corto(motivo, de string) string {
	titulo, n, ok := Unido(motivo)
	if !ok {
		return motivo
	}
	return titulo + " · " + de + strconv.Itoa(n)
}

// Otros va incrustado en lo que la API da de un cambio y en lo que se lee de ella. Vacío si el cambio no vino de una
// propuesta o la unió quien la propuso y nadie más aportó.
type Otros struct {
	MergedBy  string   `json:"merged_by,omitempty"`
	CoAuthors []string `json:"co_authors,omitempty"`
	// ApprovedBySuggester son quienes la aprobaron habiendo sugerido parte, porque no había nadie más que pudiera.
	ApprovedBySuggester []string `json:"approved_by_suggester,omitempty"`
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
	for _, who := range c.ApprovedBySuggester {
		parts = append(parts, "aprobado por @"+who+", que sugirió parte del cambio") // idioma: no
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
