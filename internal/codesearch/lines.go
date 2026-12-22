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
	maxSpansPerLine = 1000
	// MaxKeptSpans: tramos que se guardan de una línea para marcarlos; las coincidencias se cuentan todas.
	MaxKeptSpans = 32
	// workPerLine acota, en bytes por instrucción del programa, lo que el motor puede trabajar en una línea sin que nadie mire el
	// plazo: de ahí salen cuánto de una línea se mira y cuántas coincidencias se buscan en ella.
	workPerLine = 8_000_000
)

// Normalize unifica los saltos de línea y quita el último, igual que la vista de archivo, para que `#L12` apunte a la misma línea.
func Normalize(src string) string {
	t := strings.ReplaceAll(src, "\r\n", "\n")
	t = strings.ReplaceAll(t, "\r", "\n")
	return strings.TrimSuffix(t, "\n")
}

// Find busca en un archivo línea por línea (una coincidencia nunca cruza un salto de línea) y arma los bloques con `ctx` líneas de
// contexto a cada lado. Devuelve nil si no hay coincidencias.
func Find(m *Matcher, content string, ctx int) *Found {
	return find(m, content, ctx, func(int) bool { return false })
}

// lineSpans busca en una línea sin pasar del trabajo por línea: cut dice que solo se miró el principio. Cada coincidencia puede
// volver a recorrer lo que queda de línea, así que cuanto más larga y más cara, menos coincidencias se buscan.
func lineSpans(m *Matcher, ln string) (locs [][]int, scanned int, cut bool) {
	if limit := max(workPerLine/max(m.cost, 1), 256); len(ln) > limit {
		for limit > 0 && !utf8.RuneStart(ln[limit]) {
			limit--
		}
		ln, cut = ln[:limit], true
	}
	n := maxSpansPerLine
	if m.Literal == "" { // un texto literal no vuelve atrás
		n = min(max(workPerLine/(max(len(ln), 1)*max(m.cost, 1)), 1), n)
	}
	locs = m.Re.FindAllStringIndex(ln, n)
	// Lo que acaba justo en el corte puede no coincidir en la línea entera (`x$`).
	if cut && len(locs) > 0 && locs[len(locs)-1][1] == len(ln) {
		locs = locs[:len(locs)-1]
	}
	return locs, len(ln), cut
}

// find es Find con un freno: stop se pregunta antes de cada línea con los bytes que se miraron desde la anterior, y si dice que sí
// se devuelve lo hallado hasta ahí. El texto no se parte en una lista de líneas (16 bytes cada una, y un archivo de 1 MiB puede
// ser un millón de líneas vacías): de cada coincidencia se guarda dónde empieza su línea y el contexto se busca desde ahí.
func find(m *Matcher, content string, ctx int, stop func(scanned int) bool) *Found {
	text := Normalize(content)
	type hit struct {
		i, at int // número de línea (desde 0) y el byte donde empieza
		spans [][2]int
	}
	var hits []hit
	f := &Found{}
	scanned := 0
	for i, at := 0, 0; at <= len(text); i++ {
		ln, start := lineAt(text, at), at
		at += len(ln) + 1
		if ln == "" {
			continue
		}
		if stop(scanned) {
			break
		}
		locs, n, cut := lineSpans(m, ln)
		scanned = n
		f.Capped = f.Capped || cut
		if len(locs) == 0 {
			continue
		}
		total := 0
		spans := make([][2]int, 0, min(len(locs), MaxKeptSpans))
		for _, l := range locs {
			if l[1] > l[0] { // las coincidencias vacías (a*) no se marcan
				total++
				if len(spans) < MaxKeptSpans {
					spans = append(spans, [2]int{l[0], l[1]})
				}
			}
		}
		if total == 0 {
			continue
		}
		f.Matches++
		f.Total += total
		if len(hits) >= MaxLinesPerFile {
			f.Capped = true
			continue
		}
		f.Trimmed = f.Trimmed || total > MaxKeptSpans
		hits = append(hits, hit{i, start, spans})
	}
	if len(hits) == 0 {
		return nil
	}
	// bloques: las líneas de contexto de dos coincidencias cercanas se funden
	var cur Block
	last := -1 // última línea ya emitida
	// emit añade la línea i, que empieza en at, y devuelve dónde empieza la siguiente.
	emit := func(i, at int, spans [][2]int, isHit bool) int {
		raw := lineAt(text, at)
		ln := clip(raw, spans)
		ln.N = i + 1
		ln.Hit = isHit
		cur = append(cur, ln)
		last = i
		return at + len(raw) + 1
	}
	for k, h := range hits {
		from := max(h.i-ctx, 0)
		if last >= 0 && from > last+1 {
			f.Blocks = append(f.Blocks, cur)
			cur = nil
		}
		i, at := h.i, h.at
		for ; i > max(from, last+1); i-- {
			at = strings.LastIndexByte(text[:at-1], '\n') + 1
		}
		for ; i < h.i; i++ {
			at = emit(i, at, nil, false)
		}
		at = emit(h.i, h.at, h.spans, true)
		for i := h.i + 1; i <= h.i+ctx && at <= len(text); i++ {
			if k+1 < len(hits) && hits[k+1].i == i {
				break
			}
			at = emit(i, at, nil, false)
		}
	}
	if len(cur) > 0 {
		f.Blocks = append(f.Blocks, cur)
	}
	return f
}

// lineAt es la línea que empieza en el byte at, sin su salto.
func lineAt(text string, at int) string {
	if end := strings.IndexByte(text[at:], '\n'); end >= 0 {
		return text[at : at+end]
	}
	return text[at:]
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
