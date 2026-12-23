package claves

import (
	"slices"
	"strings"

	"jighub/internal/secretos"
)

// RedactFile tapa en el texto de un archivo entero lo que las reglas reconocen como clave, sin cambiar el número de líneas: una
// clave PEM ocupa varias y línea a línea (Redact) no se reconoce. text lleva los saltos ya como «\n». Como en Redact, no hay
// excepciones por ruta. ok es false si hay más coincidencias de las que se miran: entonces no se enseña nada del archivo.
func RedactFile(text string) (out string, ok bool) {
	var spans [][2]int
	lower := ""
	for _, f := range secretos.Formatos {
		if f.Buscar("", text, maxRaw, &lower, func(at, end int) bool {
			spans = append(spans, [2]int{at, end})
			return true
		}) {
			return "", false
		}
	}
	if len(spans) == 0 {
		return text, true
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	var b strings.Builder
	done := 0 // hasta dónde está copiado o tapado
	for _, s := range spans {
		at, end := max(s[0], done), s[1]
		if end <= at {
			continue
		}
		b.WriteString(text[done:at])
		for i, part := range strings.Split(text[at:end], "\n") {
			if i > 0 {
				b.WriteByte('\n')
			}
			if part != "" {
				b.WriteString(Mask)
			}
		}
		done = end
	}
	b.WriteString(text[done:])
	return b.String(), true
}
