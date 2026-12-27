package issues

import (
	"strings"

	"jighub/internal/textos"
)

// WithFactoryNames hace que se encuentren las etiquetas de fábrica por su nombre en inglés. Es solo para consultar: la casilla,
// las direcciones y lo guardado siguen con lo escrito. q es una copia, y sus listas se hacen nuevas.
func (q Query) WithFactoryNames() Query {
	var all, some, none []string
	for _, group := range q.AnyLabels {
		var names []string
		for _, n := range strings.Split(group, ",") {
			names = append(names, textos.NombresBuscados(n)...)
		}
		some = append(some, strings.Join(names, ","))
	}
	for _, n := range q.Labels {
		if names := textos.NombresBuscados(n); len(names) > 1 {
			some = append(some, strings.Join(names, ",")) // basta cualquiera de los dos
		} else {
			all = append(all, n)
		}
	}
	for _, n := range q.NotLabels {
		none = append(none, textos.NombresBuscados(n)...)
	}
	q.Labels, q.AnyLabels, q.NotLabels = all, some, none
	return q
}
