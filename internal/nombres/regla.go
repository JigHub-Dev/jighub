package nombres

import (
	"regexp"
	"unicode/utf8"
)

// Regla es la forma de un nombre y cuántos caracteres puede tener. El largo se cuenta aparte: repetir \p{L} hasta 63 veces guarda 63 copias de
// la tabla de letras de Unicode, más de 1 MB por expresión en cada proceso.
type Regla struct {
	forma *regexp.Regexp
	max   int
}

// Nueva hace la regla; forma va de ^ a $ y sin repeticiones con tope.
func Nueva(forma string, max int) Regla { return Regla{regexp.MustCompile(forma), max} }

// MatchString dice si s cumple la regla.
func (r Regla) MatchString(s string) bool {
	return len(s) <= r.max*utf8.UTFMax && utf8.RuneCountInString(s) <= r.max && r.forma.MatchString(s)
}
