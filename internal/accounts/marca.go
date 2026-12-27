package accounts

import (
	"strings"
	"unicode"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// PlatformImitation dice por qué el nombre de una aplicación puede pasar por jighub o engaña al leerlo: lleva caracteres que
// no se ven o que cambian el orden del texto, imita un nombre reservado o nombra a jig o a jighub. Vacío si no.
func PlatformImitation(name string) string {
	if why := Imitation(name); why != "" {
		return why
	}
	var all strings.Builder
	for _, word := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) }) {
		if reading, _, _ := asciiReading(word, false); reading != "" {
			word = reading
		}
		sk := Skeleton(word)
		if sk == Skeleton("jig") || sk == Skeleton("jigd") {
			return textos.OrgDLooksJighub.En(idioma.ES)
		}
		all.WriteString(sk)
	}
	// «jig hub» y «j.i.g.h.u.b» se leen igual que «jighub».
	if strings.Contains(all.String(), Skeleton("jighub")) {
		return textos.OrgDLooksJighub.En(idioma.ES)
	}
	return ""
}
