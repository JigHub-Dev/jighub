package claves

import (
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/secretos"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// El texto que sale de jighub (internal/tapado) se marca con los mismos formatos (internal/secretos).
func init() { tapado.Registrar(Marcar) }

const marca = "[clave tapada: " // idioma: no: lo tapado no sabe quién lo leerá

// Marcar cambia en un texto cada clave por «[clave tapada: tipo]», sin dejar nada del valor. Vale para varias líneas y, como en
// Redact, no hay excepciones por ruta. También tapa la que un recorte dejó a medias al final de una línea acabada en «…».
func Marcar(text string) string {
	type tramo struct {
		at, end, regla int // regla: índice en secretos.Formatos; -1, recortada
	}
	var tramos []tramo
	lower := ""
	for i, f := range secretos.Formatos {
		if f.Buscar("", text, maxRaw, &lower, func(at, end int) bool {
			tramos = append(tramos, tramo{at, end, i})
			return true
		}) {
			return marca + "demasiadas en este texto]" // idioma: no: lo tapado no sabe quién lo leerá
		}
	}
	desde := 0
	for _, linea := range strings.SplitAfter(text, "\n") {
		if cuerpo, cortada := strings.CutSuffix(strings.TrimRight(linea, "\r\n"), "…"); cortada {
			for _, s := range cutSpans(cuerpo) {
				tramos = append(tramos, tramo{desde + s[0], desde + s[1], -1})
			}
		}
		desde += len(linea)
	}
	if len(tramos) == 0 {
		return text
	}
	slices.SortFunc(tramos, func(a, b tramo) int { return a.at - b.at })
	var out strings.Builder
	done := 0 // hasta dónde está copiado o tapado
	for i := 0; i < len(tramos); {
		at, end, regla := tramos[i].at, tramos[i].end, tramos[i].regla
		// Lo que se solapa es la misma clave: manda el formato más concreto, que va antes en la lista.
		for i++; i < len(tramos) && tramos[i].at < end; i++ {
			end = max(end, tramos[i].end)
			if n := tramos[i].regla; n >= 0 && (regla < 0 || n < regla) {
				regla = n
			}
		}
		tipo := textos.CuentasTokensClaveRecortada.En(idioma.ES) // lo tapado no sabe quién lo leerá
		if regla >= 0 {
			tipo = secretos.Formatos[regla].Nombre.En(idioma.ES)
		}
		out.WriteString(text[done:at])
		out.WriteString(marca + tipo + "]")
		done = end
	}
	out.WriteString(text[done:])
	return out.String()
}
