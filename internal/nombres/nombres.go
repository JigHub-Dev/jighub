// Package nombres reúne las reglas comunes para los nombres de archivo que llegan de fuera.
package nombres

import "unicode"

const (
	zwnj   = 0x200C // separa letras que se unirían (persa, escrituras de la India)
	zwj    = 0x200D // las une, y compone emoji
	vs15   = 0xFE0E // forma de texto
	vs16   = 0xFE0F // forma de emoji
	keycap = 0x20E3
)

// joining son las escrituras en las que ZWNJ y ZWJ cambian la forma de las letras.
var joining = []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian, unicode.Devanagari,
	unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada,
	unicode.Malayalam, unicode.Sinhala, unicode.Myanmar, unicode.Khmer}

// Hidden dice si un nombre lleva caracteres que no se ven o cambian el orden en que se lee: control, formato (también los de
// dirección del texto), rellenos en blanco y selectores de variación. ZWNJ, ZWJ y los selectores de emoji pasan solo donde se
// ven: entre letras de una escritura que los usa o dentro de un emoji.
func Hidden(s string) bool {
	r := []rune(s)
	for i, c := range r {
		switch {
		case c == zwnj || c == zwj:
			if !joins(r, i) {
				return true
			}
		case c == vs15 || c == vs16:
			if !selects(r, i) {
				return true
			}
		case unicode.IsControl(c) || unicode.In(c, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Variation_Selector,
			unicode.Other_Default_Ignorable_Code_Point) || c == 0x2800: // U+2800: braille en blanco
			return true
		}
	}
	return false
}

func emoji(c rune) bool {
	return unicode.Is(unicode.So, c) && c != 0x2800 || c >= 0x1F3FB && c <= 0x1F3FF
}

// selects: el selector sigue a un símbolo que tiene las dos formas, o es el de una tecla (1️⃣).
func selects(r []rune, i int) bool {
	if i == 0 {
		return false
	}
	p := r[i-1]
	if i+1 < len(r) && r[i+1] == keycap {
		return p == '#' || p == '*' || p >= '0' && p <= '9'
	}
	return emoji(p) || unicode.Is(unicode.Sm, p) && p > 0x7F || p == 0x203C || p == 0x2049
}

func joins(r []rune, i int) bool {
	j, mark := i-1, false
	for j >= 0 && (unicode.IsMark(r[j])) { // vocales, virama y selectores entre la letra y el unidor
		j, mark = j-1, true
	}
	if j < 0 {
		return false
	}
	if r[i] == zwj && emoji(r[j]) {
		return i+1 < len(r) && emoji(r[i+1])
	}
	if !unicode.In(r[j], joining...) {
		return false
	}
	if i+1 < len(r) && unicode.IsLetter(r[i+1]) {
		return unicode.In(r[i+1], joining...)
	}
	return mark // tras un virama puede cerrar la palabra
}
