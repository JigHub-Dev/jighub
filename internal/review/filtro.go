package review

import (
	"strings"
	"unicode"
)

// Filtrar la historia por estado de revisión: «revisión:sin-revisar» en la búsqueda del Tronco y `review` en la API.

// FilterWindow es cuántos cambios con ese estado mira una página; con más, la siguiente sigue desde el último.
const FilterWindow = 2000

// FilterStates son los estados por los que se puede filtrar, los mismos que dice Summary.State.
var FilterStates = []string{"sin-revisar", "con-reparos", "revisado", "reparos-resueltos"}

// FilterState traduce lo que se escribe a un estado de Summary.State; ok es false si no se entiende.
func FilterState(v string) (state string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "sin-revisar", "sinrevisar", "sin", "pendiente", "unreviewed":
		return "sin-revisar", true
	case "con-reparos", "reparos", "concerns":
		return "con-reparos", true
	case "revisado", "ok", "reviewed":
		return "revisado", true
	case "reparos-resueltos", "resueltos", "resolved":
		return "reparos-resueltos", true
	}
	return "", false
}

// SplitQuery separa de una búsqueda «revisión:x» (también «revision:», «review:» e «is:sin-revisar»). Lo que va entre
// comillas es texto y no se toca. Si se repite, vale el último.
func SplitQuery(q string) (rest, value string, found bool) {
	var words []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		word := cur.String()
		cur.Reset()
		if word == "" {
			return
		}
		key, v, has := strings.Cut(word, ":")
		switch key = strings.ToLower(key); {
		case has && (key == "revisión" || key == "revision" || key == "review"):
			value, found = v, true
		case has && key == "is" && strings.EqualFold(v, "sin-revisar"):
			value, found = v, true
		default:
			words = append(words, word)
		}
	}
	for _, r := range q {
		if r == '"' {
			quoted = !quoted
		}
		if unicode.IsSpace(r) && !quoted {
			flush()
			continue
		}
		cur.WriteRune(r)
	}
	flush()
	return strings.Join(words, " "), value, found
}
