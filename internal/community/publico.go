package community

// Lo que la web y la API de comunidad leen igual: los parámetros de Explorar. Quién ve qué está en visibilidad.go.

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/issues"
)

// maxFilterRunes acota lo que se acepta de la URL para un lenguaje o una licencia.
const maxFilterRunes = 40

// maxExploreText es lo más largo que se busca en Explorar: se compara contra nombre y descripción de cada proyecto.
const maxExploreText = 200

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

// ParseExploreQuery lee los parámetros de Explorar de una URL: orden, q, tema, lenguaje, licencia, verde=1, ayuda=1,
// actividad=<días> y trabajando=con|sin. q admite además los mismos filtros escritos (ReadExploreText); un parámetro manda
// sobre lo escrito. Lo que no se reconoce se ignora y el orden vuelve a «En movimiento». No fija página.
func ParseExploreQuery(v url.Values) ExploreQuery {
	text := strings.TrimSpace(v.Get("q"))
	if r := []rune(text); len(r) > maxExploreText {
		text = string(r[:maxExploreText])
	}
	q, _ := ReadExploreText(text)
	if o := v.Get("orden"); o != "" {
		q.Sort = o
	}
	if t := CleanFilter(v.Get("tema")); t != "" {
		q.Topic = t
	}
	if l := CleanFilter(v.Get("lenguaje")); l != "" {
		q.Language = l
	}
	if l := CleanFilter(v.Get("licencia")); l != "" {
		q.License = l
	}
	q.GreenOnly = q.GreenOnly || v.Get("verde") == "1"
	q.HelpWanted = q.HelpWanted || v.Get("ayuda") == "1"
	if from, good := activeSince(v.Get("actividad")); good {
		q.Active = issues.DateRange{From: from}
	}
	if !slices.Contains(ExploreSorts, q.Sort) {
		q.Sort = SortMoving
	}
	switch w := v.Get("trabajando"); w {
	case AgentsWith, AgentsWithout:
		q.Agents = w
	}
	return q
}

// ExploreSorts son los órdenes de Explorar.
var ExploreSorts = []string{SortMoving, SortWeek, SortSwarms, SortNew, SortStars}

// ExploreFiltersHint resume los filtros que se escriben en la caja: los dicen la web, la API, MCP y `jh`.
const ExploreFiltersHint = "tema:, lenguaje:, licencia:, is:verde, is:busca-ayuda, is:con-agentes, is:sin-agentes, actividad:<días>, actualizado: y orden:" // idioma: no

// maxActiveDays es lo más atrás que mira actividad:.
const maxActiveDays = 3650

// activeSince es el día desde el que cuenta «con actividad en los últimos N días».
func activeSince(raw string) (time.Time, bool) {
	days, err := strconv.Atoi(strings.TrimSuffix(raw, "d"))
	if err != nil || days <= 0 {
		return time.Time{}, false
	}
	return time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -min(days, maxActiveDays)), true
}

// ReadExploreText separa de lo escrito en la caja los filtros de Explorar, con la forma de los de issues. Lo que no es un
// filtro queda en Text. filtered dice si había alguno.
func ReadExploreText(raw string) (q ExploreQuery, filtered bool) {
	var words []string
	for _, tok := range issues.SplitTerms(raw) {
		name, val, found := strings.Cut(tok, ":")
		if !found || val == "" || !q.applyFilter(strings.ToLower(name), issues.UnquoteTerm(val)) {
			words = append(words, tok)
			continue
		}
		filtered = true
	}
	q.Text = strings.TrimSpace(raw)
	if filtered {
		q.Text = strings.Join(words, " ")
	}
	return q, filtered
}

// applyFilter atiende un término «nombre:valor»; false = es texto.
func (q *ExploreQuery) applyFilter(name, val string) bool {
	v := strings.ToLower(val)
	switch name {
	case "tema", "topic":
		q.Topic = CleanFilter(v)
	case "lenguaje", "language":
		q.Language = CleanFilter(val)
	case "licencia", "license":
		q.License = CleanFilter(val)
	case "actividad":
		from, good := activeSince(v)
		if !good {
			return false
		}
		q.Active.From = from
	case "actualizado", "updated": // las mismas fechas que en los issues
		d := issues.ParseQuery("actualizado:" + val).Updated
		if d.IsZero() {
			return false
		}
		if !d.From.IsZero() {
			q.Active.From = d.From
		}
		if !d.To.IsZero() {
			q.Active.To = d.To
		}
	case "is", "es", "busca":
		switch {
		case name == "busca" && v == "ayuda", name != "busca" && v == "busca-ayuda":
			q.HelpWanted = true
		case name != "busca" && v == "verde":
			q.GreenOnly = true
		case name != "busca" && v == "con-agentes":
			q.Agents = AgentsWith
		case name != "busca" && v == "sin-agentes":
			q.Agents = AgentsWithout
		default:
			return false
		}
	case "orden", "sort":
		switch v {
		case SortMoving, SortNew, SortStars, SortSwarms, SortWeek:
			q.Sort = v
		default:
			return false
		}
	default:
		return false
	}
	return true
}
