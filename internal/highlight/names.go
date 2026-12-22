package highlight

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Marcado de identificadores: sobre el HTML que entrega Lines se localizan los tramos `<span class="hl-nf">nombre</span>` de los
// tokens de nombre y se envuelven en un enlace cuando el nombre está definido en el proyecto (internal/symbols). El HTML sigue
// siendo seguro: solo se añade marcado propio y el texto de cada token se copia tal cual (ya viene escapado).

// nameClasses son las clases de chroma (sin ClassPrefix) que son nombres de programa. No entran los nombres de etiquetas y atributos HTML (nt,
// na), los nombres incorporados del lenguaje (nb, bp) ni los espacios de nombres (nn).
var nameClasses = map[string]bool{
	"n": true, "nf": true, "nc": true, "nx": true, "no": true, "nv": true, "nd": true, "ne": true, "py": true, "fm": true,
	"vc": true, "vg": true, "vi": true,
}

func isNameClass(cls string) bool {
	short, ok := strings.CutPrefix(cls, ClassPrefix)
	return ok && nameClasses[short]
}

// MaxLinks es el tope de enlaces por archivo; pasado él se deja el resto sin marcar para no hinchar la página.
const MaxLinks = 8000

// nextSpan localiza el siguiente `<span class="X">texto</span>` desde la posición from de la línea. Devuelve el inicio y el fin del tramo
// completo, la clase y el texto.
func nextSpan(line string, from int) (start, end int, class, text string, ok bool) {
	const open = `<span class="`
	i := strings.Index(line[from:], open)
	if i < 0 {
		return
	}
	start = from + i
	c0 := start + len(open)
	cq := strings.IndexByte(line[c0:], '"')
	if cq < 0 {
		return
	}
	class = line[c0 : c0+cq]
	t0 := c0 + cq
	if !strings.HasPrefix(line[t0:], `">`) {
		return
	}
	t0 += 2
	te := strings.Index(line[t0:], "</span>")
	if te < 0 {
		return
	}
	text = line[t0 : t0+te]
	end = t0 + te + len("</span>")
	ok = true
	return
}

// isIdent dice si un texto es un identificador de programa (letras, dígitos, guion bajo y $), sin entidades HTML.
func isIdent(s string) bool {
	if s == "" || len(s) > 120 {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r == '$' || unicode.IsLetter(r):
		case i > 0 && unicode.IsDigit(r):
		default:
			return false
		}
	}
	return utf8.ValidString(s)
}

// NameTokens devuelve los nombres distintos que aparecen como tokens de nombre en las líneas resaltadas.
func NameTokens(lines []string) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, line := range lines {
		for pos := 0; pos < len(line); {
			_, e, cls, text, ok := nextSpan(line, pos)
			if !ok {
				break
			}
			pos = e
			if isNameClass(cls) && isIdent(text) {
				if _, dup := seen[text]; !dup {
					seen[text] = struct{}{}
					out = append(out, text)
				}
			}
		}
	}
	return out
}

// LinkNames envuelve en un enlace los tokens de nombre cuyo texto está en known. href arma la dirección de cada nombre. Devuelve
// las mismas líneas (sin copiarlas) si no hubo nada que marcar, y cuántos enlaces puso.
func LinkNames(lines []string, known map[string]bool, href func(name string) string) ([]string, int) {
	if len(known) == 0 {
		return lines, 0
	}
	hrefs := map[string]string{}
	var out []string
	n := 0
	for li, line := range lines {
		var b strings.Builder
		last := 0
		changed := false
		for pos := 0; pos < len(line) && n < MaxLinks; {
			s, e, cls, text, ok := nextSpan(line, pos)
			if !ok {
				break
			}
			pos = e
			if !isNameClass(cls) || !known[text] || !isIdent(text) {
				continue
			}
			h, have := hrefs[text]
			if !have {
				h = html.EscapeString(href(text))
				hrefs[text] = h
			}
			b.WriteString(line[last:s])
			b.WriteString(`<a class="sim" href="` + h + `">`)
			b.WriteString(line[s:e])
			b.WriteString(`</a>`)
			last = e
			changed = true
			n++
		}
		if changed {
			if out == nil {
				out = make([]string, len(lines))
				copy(out, lines)
			}
			b.WriteString(line[last:])
			out[li] = b.String()
		}
	}
	if out == nil {
		return lines, 0
	}
	return out, n
}
