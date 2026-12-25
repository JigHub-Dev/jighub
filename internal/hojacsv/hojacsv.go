// Package hojacsv es la regla de las celdas de texto de las exportaciones CSV.
package hojacsv

import (
	"strings"
	"unicode"
)

// Celda deja un texto en una sola línea, sin lo que no se ve, y sin que una hoja de cálculo lo tome por fórmula. Se limpia
// antes de mirar por dónde empieza: un carácter invisible delante de un «=» no lo esconde.
func Celda(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\r' || r == '\n' || r == 0x2028 || r == 0x2029:
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s))
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}
