package claves

import (
	"slices"
	"strings"

	"jighub/internal/secretos"
)

// Mask es lo que se pinta donde había una clave.
const Mask = "••••••"

// maxRedact es lo más que se mira de una línea: de sobra para una clave que empiece en lo que se enseña de ella.
const maxRedact = 4096

// cutTails completa una línea recortada para que las reglas reconozcan lo que quedó partido: la comilla que cierra una
// contraseña y el servidor que falta, o al que le falta el final, en una dirección de base de datos.
var cutTails = []string{`"`, "@db.invalid.com", ".invalid.com"}

// Redact tapa en una línea que se va a enseñar (la firma de un símbolo, un uso) lo que las reglas reconocen como clave. Aquí no
// hay excepciones por ruta (vale también la forma de un .env, y las contraseñas de las pruebas): tapar de más no cuesta nada.
// Una línea ya recortada, que acaba en «…» como las que se guardaron sin tapar, se completa antes de mirarla. De una línea muy
// larga solo se mira el principio, y vuelve recortada.
func Redact(line string) string {
	if len(line) > maxRedact {
		line = strings.ToValidUTF8(line[:maxRedact], "") + "…"
	}
	var spans [][2]int
	lower := ""
	for _, f := range secretos.Formatos {
		f.Buscar("", line, maxRaw, &lower, func(at, end int) bool {
			spans = append(spans, [2]int{at, end})
			return true
		})
	}
	if body, cut := strings.CutSuffix(line, "…"); cut {
		spans = append(spans, cutSpans(body)...)
	}
	if len(spans) == 0 {
		return line
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	var out strings.Builder
	done := 0 // hasta dónde está copiado o tapado
	for i, s := range spans {
		if i > 0 && s[0] <= done {
			done = max(done, s[1])
			continue
		}
		out.WriteString(line[done:s[0]])
		out.WriteString(Mask)
		done = s[1]
	}
	out.WriteString(line[done:])
	return out.String()
}

// cutSpans son las claves que el recorte dejó a medias al final de body.
func cutSpans(body string) (spans [][2]int) {
	for _, tail := range cutTails {
		text, lower := body+tail, ""
		for _, f := range secretos.Formatos {
			f.Buscar("", text, maxRaw, &lower, func(at, end int) bool {
				if at < len(body) {
					spans = append(spans, [2]int{at, min(end, len(body))})
				}
				return true
			})
		}
	}
	// Un token a medias no tiene el largo que piden las reglas: basta su prefijo público seguido de caracteres de token.
	for _, f := range secretos.Formatos {
		for _, pre := range f.Prefijos {
			i := strings.LastIndex(body, pre)
			if i < 0 {
				continue
			}
			from := i + len(pre)
			if len(body)-from >= 4 && !strings.ContainsFunc(body[from:], notTokenRune) {
				spans = append(spans, [2]int{from, len(body)})
			}
		}
	}
	return spans
}

func notTokenRune(c rune) bool {
	return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-')
}
