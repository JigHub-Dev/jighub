package wiki

// Cómo se lee lo que se busca en la wiki: sin distinguir mayúsculas ni tildes; con varias palabras, las páginas que las tienen
// todas; entre comillas, la frase tal cual. La comparten la wiki y la búsqueda de todo jighub.

import "strings"

const maxTerms = 8

// foldAccents es el «translate» de las consultas (wiki.sql): las dos cosas pliegan igual o no se encuentran.
var foldAccents = strings.NewReplacer("á", "a", "à", "a", "ä", "a", "é", "e", "è", "e", "ë", "e", "í", "i", "ì", "i", "ï", "i",
	"ó", "o", "ò", "o", "ö", "o", "ú", "u", "ù", "u", "ü", "u", "ñ", "n")

var likeEscape = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// Terms parte query en lo que hay que encontrar: patterns son los patrones de LIKE, uno por palabra o frase, y first la primera,
// para recortar el trozo que se enseña. Sin nada que buscar, patterns va vacío: con él la consulta no se hace.
func Terms(query string) (patterns []string, first string) {
	add := func(term string) {
		term = foldAccents.Replace(strings.ToLower(strings.Join(strings.Fields(term), " ")))
		if term == "" || len(patterns) == maxTerms {
			return
		}
		if first == "" {
			first = term
		}
		patterns = append(patterns, "%"+likeEscape.Replace(term)+"%")
	}
	for i, part := range strings.Split(query, `"`) {
		if i%2 == 1 { // entre comillas
			add(part)
			continue
		}
		for _, word := range strings.Fields(part) {
			add(word)
		}
	}
	return patterns, first
}
