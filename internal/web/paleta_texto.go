package web

import (
	"jighub/internal/web/vistas/vcomunidad"
	"regexp"
	"strconv"
	"strings"
)

// Cómo lee la paleta ⌘K lo que se escribe y cuánto se parece a cada nombre. Puro, sin base ni jig (paleta_texto_test.go).

// Puntos de una coincidencia: igual, prefijo, prefijo de una palabra, dentro y letras en orden.
const (
	matchExact      = 100
	matchPrefix     = 80
	matchWord       = 65
	matchInside     = 45
	matchSubsequent = 20
)

// nameScore dice cuánto se parece needle (ya pasado por fold) a un nombre; 0 es que no.
func nameScore(needle, name string) int {
	if needle == "" || name == "" {
		return 0
	}
	name = vcomunidad.Fold(name)
	switch {
	case name == needle:
		return matchExact
	case strings.HasPrefix(name, needle):
		return matchPrefix
	}
	for i := strings.Index(name, needle); i > 0; {
		if strings.ContainsRune(" -_./:(#@", rune(name[i-1])) {
			return matchWord
		}
		j := strings.Index(name[i+1:], needle)
		if j < 0 {
			break
		}
		i += j + 1
	}
	if len(needle) >= 2 && strings.Contains(name, needle) {
		return matchInside
	}
	if len(needle) >= 3 && name[0] == needle[0] && subsequence(needle, name) {
		return matchSubsequent
	}
	return 0
}

// phraseScore puntúa una frase frente a un título: entera o, si no, con todas sus palabras en cualquier orden.
func phraseScore(needle, title string) int {
	if sc := nameScore(needle, title); sc >= matchInside {
		return sc
	}
	words := strings.Fields(needle)
	if len(words) < 2 {
		return 0
	}
	low := vcomunidad.Fold(title)
	for _, w := range words {
		if !strings.Contains(low, w) {
			return 0
		}
	}
	return matchInside - 5
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// containsPatterns son los patrones LIKE que piden cada palabra en cualquier sitio. Sin palabras no pide nada.
func containsPatterns(needle string) []string {
	out := []string{}
	for _, w := range strings.Fields(needle) {
		out = append(out, "%"+likeEscaper.Replace(w)+"%")
	}
	return out
}

// subsequencePattern pide las letras de needle en orden (con huecos).
func subsequencePattern(needle string) string {
	var b strings.Builder
	b.WriteByte('%')
	for _, r := range needle {
		if r == ' ' {
			continue
		}
		b.WriteString(likeEscaper.Replace(string(r)))
		b.WriteByte('%')
	}
	return b.String()
}

// paletteQuery es lo escrito en la paleta, ya separado en sus atajos.
type paletteQuery struct {
	text     string // lo que se busca por nombre, pasado por fold y sin prefijos
	tx       uint64 // @N
	issue    uint64 // #N
	ProjectV string `json:"-"` // «proyecto» u «org/proyecto» escrito delante de @N o #N
	people   bool   // «@nombre»
	symbols  bool   // «#nombre»
}

var paletteNumberRe = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)?|[A-Za-z0-9][A-Za-z0-9._-]*)?([@#])([0-9]{1,9})$`)

// parsePaletteQuery reconoce los atajos: `@123` (cambio), `#45` (issue), `123` (los dos), `proyecto#45`, `org/proyecto@123`,
// `@nombre` (persona) y `#nombre` (símbolo). Lo demás es texto.
func parsePaletteQuery(raw string) paletteQuery {
	low := vcomunidad.Fold(strings.TrimSpace(raw))
	if m := paletteNumberRe.FindStringSubmatch(low); m != nil {
		n, _ := strconv.ParseUint(m[3], 10, 64)
		q := paletteQuery{ProjectV: m[1]}
		if m[2] == "@" {
			q.tx = n
		} else {
			q.issue = n
		}
		return q
	}
	switch {
	case strings.HasPrefix(low, "@"):
		return paletteQuery{text: strings.TrimSpace(low[1:]), people: true}
	case strings.HasPrefix(low, "#"):
		return paletteQuery{text: strings.TrimSpace(low[1:]), symbols: true}
	}
	if n, err := strconv.ParseUint(low, 10, 32); err == nil {
		return paletteQuery{text: low, tx: n, issue: n}
	}
	return paletteQuery{text: low}
}
