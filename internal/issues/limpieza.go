package issues

import (
	"strings"
	"unicode"

	"jighub/internal/md"
)

// copyableText es md.CopyableText (quita lo que se copia sin verse y deja el persa, los emojis compuestos y las banderas),
// con los separadores de línea de Unicode como salto y sin el uso privado. Sin nada que quitar, s vuelve byte a byte.
func copyableText(s string) (text string, hidden bool) {
	s2 := strings.Map(func(r rune) rune {
		switch {
		case r == '\u2028' || r == '\u2029':
			hidden = true
			return '\n'
		case unicode.Is(unicode.Co, r):
			hidden = true
			return -1
		}
		return r
	}, s)
	text, cut := md.CopyableText(s2)
	if !hidden && !cut {
		return s, false
	}
	return text, true
}
