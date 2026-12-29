package codesearch

import (
	"strings"
	"unicode/utf8"
)

// Line es una línea de un resultado: la que coincide (con sus tramos) o una de contexto.
type Line struct {
	N     int      // número de línea, desde 1, el mismo que muestra la vista de archivo
	Text  string   // la línea, recortada si es muy larga
	Spans [][2]int // tramos coincidentes en bytes de Text; vacío en las líneas de contexto
	Hit   bool
	Cut   bool // la línea se recortó (CutL: faltan caracteres a la izquierda; CutR: a la derecha)
	CutL  bool
	CutR  bool
}

// Block son líneas consecutivas: coincidencias y su contexto. Entre dos bloques del mismo archivo hay líneas que no se muestran.
type Block []Line

// Found es lo que se halló en un archivo.
type Found struct {
	Matches int // líneas con al menos una coincidencia
	Total   int // coincidencias, contando las repetidas dentro de una línea
	Blocks  []Block
	Capped  bool // se dejó de contar al llegar al tope por archivo
	Trimmed bool // alguna línea tiene más de MaxKeptSpans coincidencias y solo se marcan las primeras
}

// Límites de lo que se guarda por archivo y por línea.
const (
	MaxLinesPerFile = 500 // líneas coincidentes por archivo; más allá solo se cuenta que hay más
	maxLineBytes    = 100 // largo máximo mostrado de una línea; más largas se recortan alrededor de la primera coincidencia
	lineWindow      = 40  // bytes a cada lado de la primera coincidencia al recortar
	maxShownBytes   = 300 // lo más que sale de una línea recortada: una coincidencia más larga (`.+`) también se corta
	// MaxKeptSpans: tramos que se guardan de una línea para marcarlos; las coincidencias se cuentan todas.
	MaxKeptSpans = 32
)

// Normalize unifica los saltos de línea y quita el último, igual que la vista de archivo, para que `#L12` apunte a la misma línea.
func Normalize(src string) string {
	t := strings.ReplaceAll(src, "\r\n", "\n")
	t = strings.ReplaceAll(t, "\r", "\n")
	return strings.TrimSuffix(t, "\n")
}

// clip recorta una línea muy larga alrededor de su primera coincidencia y reajusta los tramos. El texto que sale es una copia:
// un trozo de la línea retendría el archivo entero mientras viva el resultado.
func clip(s string, spans [][2]int) Line {
	if len(s) <= maxLineBytes {
		return Line{Text: strings.Clone(s), Spans: spans}
	}
	start, end := 0, min(len(s), maxLineBytes)
	if len(spans) > 0 {
		start = max(spans[0][0]-lineWindow, 0)
		end = min(max(spans[0][1]+lineWindow, start+maxLineBytes/2), start+maxShownBytes, len(s))
	}
	for start > 0 && start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	for end < len(s) && !utf8.RuneStart(s[end]) {
		end++
	}
	out := Line{Text: strings.Clone(s[start:end]), Cut: true, CutL: start > 0, CutR: end < len(s)}
	for _, sp := range spans {
		a, b := max(sp[0], start), min(sp[1], end)
		if b > a {
			out.Spans = append(out.Spans, [2]int{a - start, b - start})
		}
	}
	return out
}

// Segment es un tramo de una línea, marcado si es coincidencia.
type Segment struct {
	Text string
	Hit  bool
}

// Segments parte el texto de una línea en tramos según sus coincidencias.
func (l Line) Segments() []Segment {
	if len(l.Spans) == 0 {
		return []Segment{{Text: l.Text}}
	}
	var out []Segment
	pos := 0
	for _, sp := range l.Spans {
		if sp[0] < pos || sp[1] > len(l.Text) {
			continue
		}
		if sp[0] > pos {
			out = append(out, Segment{Text: l.Text[pos:sp[0]]})
		}
		out = append(out, Segment{Text: l.Text[sp[0]:sp[1]], Hit: true})
		pos = sp[1]
	}
	if pos < len(l.Text) {
		out = append(out, Segment{Text: l.Text[pos:]})
	}
	return out
}
