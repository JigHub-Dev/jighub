package md

import (
	"html"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/bidi"
)

var (
	reCodeBlock = regexp.MustCompile(`(?s)<pre\b([^>]*)><code\b[^>]*>(.*?)</code></pre>`)
	reAnyTag    = regexp.MustCompile(`<[^>]+>`)
	reBreak     = regexp.MustCompile(`<br\b[^>]*>`)
)

// codeClass marca los únicos bloques que llevan botón: los de código escritos en markdown (con vallas o sangrados) fuera del
// HTML de la persona, salvo un <details> (renderReadme la pone y html.go la quita). La clase no la puede escribir nadie: de
// las de una persona solo salen las jh-*.
const codeClass = ` class="codigo-md"`

// CopyButtons añade el botón «Copiar» (lo maneja el `data-copiar` de la web) a los bloques con codeClass de un README ya
// saneado. Va aparte de RenderReadme porque en un feed o en un correo el botón no haría nada. Lo que se copia pasa por
// CopyableText, y lo que esta quita queda marcado, con botón o sin él.
func CopyButtons(doc string) string {
	marks := maxMarks
	return reCodeBlock.ReplaceAllStringFunc(doc, func(block string) string {
		at := reCodeBlock.FindStringSubmatchIndex(block)
		markdown := strings.Contains(block[at[2]:at[3]], codeClass)
		inner := block[at[4]:at[5]]
		text, hidden := CopyableText(html.UnescapeString(reAnyTag.ReplaceAllString(reBreak.ReplaceAllString(inner, "\n"), "")))
		if hidden {
			block = block[:at[4]] + markInHTML(inner, &marks) + block[at[5]:]
		}
		text = strings.TrimRight(text, "\n")
		// data-copiar trata «/…» como ruta del sitio.
		if !markdown || text == "" || strings.HasPrefix(text, "/") || strings.Contains(inner, "<math") || hollow(text) || stacked(text) || reordered(text, hidden) {
			return block
		}
		return `<div class="bloque-copiable">` + block + `<button type="button" class="btn btn-pequeno" data-copiar="` + html.EscapeString(text) +
			`" data-copiado="Código copiado" aria-label="Copiar este bloque">Copiar</button></div>` // idioma: no: se traduce al pintar (EnIdioma)
	})
}

// Ningún idioma apila más marcas que estas sobre una letra; más, pintan encima de los renglones vecinos y tapan la orden.
const maxStacked = 4

// stacked dice si text apila más de maxStacked marcas combinantes (Mn o Me) seguidas. Las uniones de ancho cero no cortan la racha.
func stacked(text string) bool {
	n := 0
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me):
			if n++; n > maxStacked {
				return true
			}
		case r != 0x200C && r != 0x200D:
			n = 0
		}
	}
	return false
}

// HiddenGap es lo que Flatten deja donde había un hueco que saca de la vista lo que sigue.
const HiddenGap = "\n[hueco en blanco recortado]\n" // idioma: no: texto para agentes (encargo y MCP)

// Flatten es la regla de hollow y stacked para un texto que se entrega sin botón propio que quitar (el encargo, /mcp): el
// hueco queda en una nota y las marcas apiladas de más se quitan. changed dice si tocó algo; si no, devuelve s.
func Flatten(s string) (text string, changed bool) {
	var b, run strings.Builder
	lines, blanks, marks := 0, 0, 0
	gap := func() {
		if lines > maxBlankLines+1 || blanks > maxBlankRun {
			b.WriteString(HiddenGap)
			changed = true
		} else {
			b.WriteString(run.String())
		}
		run.Reset()
		lines, blanks = 0, 0
	}
	for _, r := range s {
		if unicode.IsSpace(r) {
			marks = 0
			blanks++
			if r == '\n' {
				lines++
			}
			run.WriteRune(r)
			continue
		}
		gap()
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me):
			if marks++; marks > maxStacked {
				changed = true
				continue
			}
		case r != 0x200C && r != 0x200D:
			marks = 0
		}
		b.WriteRune(r)
	}
	gap()
	if !changed {
		return s, false
	}
	return b.String(), true
}

// Reordered dice si un bloque de código se vería en la página en otro orden que el que se copia.
func Reordered(code string) bool { return reordered(code, false) }

// reordered dice si el navegador enseñaría text en otro orden que el que se copia, por sus letras de derecha a izquierda. Unas
// palabras árabes o hebreas se leen como se escriben; lo que engaña es una cifra detrás de ellas, o un signo entre dos, sin una
// letra de izquierda a derecha por medio. Con algo oculto (hidden), la marca que se pinta en su lugar cambia el orden y
// cualquier letra así quita el botón.
func reordered(text string, hidden bool) bool {
	after, sign := false, false // detrás de una letra de derecha a izquierda; y detrás de un signo que la sigue
	for _, r := range text {
		p, _ := bidi.LookupRune(r)
		switch c := p.Class(); {
		case c == bidi.R || c == bidi.AL:
			if hidden || sign {
				return true
			}
			after = true
		case c == bidi.AN:
			return true
		case c == bidi.L || r == '\n':
			after, sign = false, false
		case !after || unicode.IsSpace(r) || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		case unicode.IsDigit(r):
			return true
		default:
			sign = true
		}
	}
	return false
}

// Un hueco así de grande saca de la vista lo que venga detrás: ese bloque no lleva botón.
const (
	maxBlankLines = 20
	maxBlankRun   = 1000
)

// hollow dice si text tiene más de maxBlankLines renglones vacíos seguidos, o un tramo de blancos de cualquier clase (también
// los duros, U+00A0) más largo que maxBlankRun.
func hollow(text string) bool {
	lines, run := 0, 0
	for _, r := range text {
		if !unicode.IsSpace(r) {
			lines, run = 0, 0
			continue
		}
		if run++; r == '\n' {
			lines++
		}
		if lines > maxBlankLines+1 || run > maxBlankRun {
			return true
		}
	}
	return false
}
