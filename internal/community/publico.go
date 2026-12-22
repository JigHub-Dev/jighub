package community

// Lo que la web y la API de comunidad leen igual: los parámetros de Explorar. Quién ve qué está en visibilidad.go.

import (
	"net/url"
	"strings"
	"unicode"
)

// maxFilterRunes acota lo que se acepta de la URL para un lenguaje o una licencia.
const maxFilterRunes = 40

// CleanFilter deja un valor de filtro legible: sin espacios en los bordes ni caracteres de control, y no más largo que maxFilterRunes.
func CleanFilter(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > maxFilterRunes {
		s = string(r[:maxFilterRunes])
	}
	return s
}

// ParseExploreQuery lee los parámetros de Explorar de una URL: orden, q, tema, lenguaje, licencia, verde=1 y
// trabajando=con|sin. Lo que no se reconoce se ignora y el orden vuelve a «En movimiento». No fija página.
func ParseExploreQuery(v url.Values) ExploreQuery {
	q := ExploreQuery{Sort: v.Get("orden"), Topic: CleanFilter(v.Get("tema")), Text: strings.TrimSpace(v.Get("q")),
		Language: CleanFilter(v.Get("lenguaje")), License: CleanFilter(v.Get("licencia")), GreenOnly: v.Get("verde") == "1"}
	switch q.Sort {
	case SortMoving, SortNew, SortStars, SortSwarms:
	default:
		q.Sort = SortMoving
	}
	switch w := v.Get("trabajando"); w {
	case AgentsWith, AgentsWithout:
		q.Agents = w
	}
	return q
}
