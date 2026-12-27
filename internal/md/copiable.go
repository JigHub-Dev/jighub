package md

// La única regla de lo que puede ir al portapapeles: «lo que se copia es lo que se ve». La usan los botones «Copiar» de los
// README y de la ayuda, y sirve para cualquier otro texto ajeno que se ofrezca copiar.

import (
	"fmt"
	"html"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CopyableText es s sin los caracteres que no se ven o que cambian el orden de lo que se ve (de control, de dirección y de
// ancho cero). hidden dice si quitó alguno; sin ninguno devuelve s byte a byte. Quien enseñe s lo pasa por MarkHidden.
func CopyableText(s string) (text string, hidden bool) {
	var b strings.Builder
	from := 0
	for i := 0; i < len(s); {
		_, size, hide := hiddenAt(s, i)
		if hide {
			b.WriteString(s[from:i])
			from, hidden = i+size, true
		}
		i += size
	}
	if !hidden {
		return s, false
	}
	b.WriteString(s[from:])
	return b.String(), true
}

// maxMarks son las marcas con su código que caben en un texto: cada una ocupa muchas veces lo que marca. Las siguientes salen
// como «�».
const maxMarks = 200

// MarkHidden es s escapado para HTML, con cada carácter que CopyableText quita cambiado por una marca visible («U+202E»).
func MarkHidden(s string) string {
	var b strings.Builder
	marks := maxMarks
	writeMarked(&b, s, 0, len(s), &marks)
	return b.String()
}

// markInHTML es MarkHidden sobre el texto de un trozo de HTML del motor; las etiquetas quedan. Cada carácter se juzga con
// sus vecinos del texto entero: el resaltado puede partir un emoji entre dos etiquetas.
func markInHTML(doc string, marks *int) string {
	tags := append(reAnyTag.FindAllStringIndex(doc, -1), []int{len(doc), len(doc)})
	var text strings.Builder
	ends := make([]int, len(tags))
	last := 0
	for i, t := range tags {
		text.WriteString(html.UnescapeString(doc[last:t[0]]))
		ends[i], last = text.Len(), t[1]
	}
	all := text.String()
	var b strings.Builder
	from := 0
	for i, t := range tags {
		writeMarked(&b, all, from, ends[i], marks)
		b.WriteString(doc[t[0]:t[1]])
		from = ends[i]
	}
	return b.String()
}

func writeMarked(b *strings.Builder, s string, from, to int, marks *int) {
	for i := from; i < to; {
		r, size, hide := hiddenAt(s, i)
		switch {
		case hide && *marks > 0:
			*marks--
			// La marca no se selecciona (readme.css): tampoco va en una copia a mano.
			fmt.Fprintf(b, `<span class="car-oculto" title="Carácter que no se ve: no se copia">U+%04X</span>`, r) // idioma: no: se traduce al pintar (EnIdioma)
		case hide:
			b.WriteRune(utf8.RuneError)
		default:
			b.WriteString(html.EscapeString(s[i : i+size]))
		}
		i += size
	}
}

// hiddenAt lee el carácter que empieza en s[i] y dice si es de los que no se ven.
func hiddenAt(s string, i int) (r rune, size int, hidden bool) {
	r, size = utf8.DecodeRuneInString(s[i:])
	switch {
	case r == '\n' || r == '\t' || r == '\r', unicode.Is(unicode.Prepended_Concatenation_Mark, r):
		return r, size, false
	case r == zwj || r == zwnj || unicode.Is(unicode.Variation_Selector, r):
		return r, size, !writes(s, i, r, size)
	case r >= 0xe0020 && r <= 0xe007f:
		return r, size, !inFlag(s, i)
	}
	// U+2028 y U+2029 cortan línea en un terminal o un editor, no en la página; U+2800 es un braille vacío.
	return r, size, r == 0x2028 || r == 0x2029 || r == 0x2800 || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point)
}

const (
	zwnj = 0x200c
	zwj  = 0x200d
)

// joiningScripts son las escrituras que usan ZWJ y ZWNJ para escribir palabras (persa y árabe, las de la India y vecinas).
var joiningScripts = []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Thaana, unicode.Nko, unicode.Mongolian,
	unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu,
	unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Myanmar, unicode.Khmer}

// writes dice si un ZWJ, un ZWNJ o un selector de variación forma parte de un emoji o de una palabra. Cada uno cuelga de un
// carácter visible: en serie no forman nada y sirven para esconder datos.
func writes(s string, i int, r rune, size int) bool {
	prev, n := utf8.DecodeLastRuneInString(s[:i])
	if n == 0 {
		return false
	}
	next, _ := utf8.DecodeRuneInString(s[i+size:]) // sin siguiente, RuneError: ni letra ni emoji
	visible := func(c rune) bool {
		return (unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsMark(c)) && !unicode.Is(unicode.Variation_Selector, c) &&
			!unicode.Is(unicode.Other_Default_Ignorable_Code_Point, c)
	}
	joins := func(c rune) bool { return visible(c) && unicode.In(c, joiningScripts...) }
	switch r {
	case zwnj:
		// «می‌خواهم», «PDF‌ها», un virama índico. Entre letras latinas o en una orden no escribe nada.
		return joins(next) && visible(prev) || joins(prev) && unicode.IsMark(prev)
	case zwj:
		if joins(prev) { // «ه‍.ش», los chillu del malayalam, las ligaduras de la India
			return next != zwj && next != zwnj
		}
		if prev == 0xfe0f { // 🏳️‍🌈
			prev, _ = utf8.DecodeLastRuneInString(s[:i-n])
		}
		return emoji(prev) && emoji(next)
	case 0xfe0e, 0xfe0f: // el estilo de un emoji o de una tecla (1️⃣)
		return next == 0x20e3 || prev >= utf8.RuneSelf && (emoji(prev) || unicode.In(prev, unicode.Sm, unicode.Po))
	case 0xfe00, 0xfe01, 0xfe02: // variantes de un signo matemático o de la puntuación china
		return unicode.In(prev, unicode.Sm, unicode.Po, unicode.Han)
	}
	// Las variantes de un ideograma o de una letra mongola.
	return unicode.Is(unicode.Han, prev) || unicode.Is(unicode.Mongolian, prev) && unicode.IsLetter(prev)
}

// emoji incluye los tonos de piel y los emoji que la tabla de Unicode de Go aún no conozca.
func emoji(r rune) bool { return unicode.Is(unicode.So, r) || r >= 0x1f000 && r <= 0x1faff }

// flags son las banderas que se escriben con etiquetas invisibles: Inglaterra, Escocia y Gales.
var flags = []string{flag("gbeng"), flag("gbsct"), flag("gbwls")}

func flag(code string) string {
	out := "\U0001F3F4"
	for _, c := range code {
		out += string(0xe0000 + c)
	}
	return out + "\U000E007F"
}

func inFlag(s string, i int) bool {
	j := strings.LastIndex(s[max(0, i-len(flags[0])):i], "\U0001F3F4")
	if j < 0 {
		return false
	}
	from := s[max(0, i-len(flags[0]))+j:]
	return slices.ContainsFunc(flags, func(f string) bool { return strings.HasPrefix(from, f) && i < len(s)-len(from)+len(f) })
}
