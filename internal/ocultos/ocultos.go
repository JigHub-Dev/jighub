// Package ocultos encuentra los caracteres que no se ven o que cambian el orden en que se lee un texto: los controles de
// dirección con los que un código dice una cosa y hace otra («Trojan Source»), los de ancho cero y los de etiqueta, con los que se
// cuelan instrucciones a un agente que la persona que revisa no ve.
//
// La misma tabla está en web/src/js/ocultos.js (el diff se pinta en el navegador): lo que cambie aquí cambia allí.
package ocultos

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// flagBase abre las banderas de subdivisión (🏴 y letras de etiqueta): ahí las etiquetas son parte del dibujo.
const flagBase = 0x1F3F4

// scan recorre un texto recordando lo anterior, que es lo que decide en las uniones de ancho cero y en las etiquetas.
type scan struct {
	prev rune
	flag bool // dentro de una secuencia de bandera
}

// hidden dice si r, después de lo visto, es un carácter oculto.
func (s *scan) hidden(r rune) bool {
	prev, flag := s.prev, s.flag
	s.prev = r
	s.flag = r == flagBase || flag && r >= 0xE0020 && r <= 0xE007E
	switch {
	case r < 0x20:
		return r != '\t' && r != '\n' && r != '\r' && r != '\f'
	case r < 0x7F:
		return false
	case r <= 0x9F:
		return true
	case r == 0x200C || r == 0x200D:
		return prev < 0x80 // entre emojis o en persa e hindi son parte del texto
	case r >= 0xE0000 && r <= 0xE007F:
		return !flag
	case r >= 0xE0100 && r <= 0xE01EF:
		return prev < 0x2E80 // selectores de variante de ideogramas: fuera de ellos no significan nada
	case r == 0x00AD, r == 0x034F, r == 0x115F, r == 0x1160, r == 0x180E, r == 0x3164, r == 0xFFA0, r == 0xFEFF, r == 0x200B,
		r >= 0x2028 && r <= 0x202E, r >= 0x2060 && r <= 0x2064, r >= 0x2066 && r <= 0x206F, r >= 0xFFF9 && r <= 0xFFFB:
		return true
	}
	return false
}

// maxListed es cuántas líneas se nombran.
const maxListed = 10

// Found es lo que hay en un archivo.
type Found struct {
	Chars int
	Lines []int // las primeras líneas (desde 1) que tienen alguno, hasta maxListed
	More  bool  // hay más líneas de las que se nombran
}

// Find busca en el texto de un archivo. La marca de orden de bytes del principio no cuenta.
func Find(data []byte) Found {
	var f Found
	var s scan
	line, last := 1, 0
	for i := 0; i < len(data); {
		r, n := utf8.DecodeRune(data[i:])
		start := i == 0
		i += n
		if r == '\n' {
			line++
		}
		if !s.hidden(r) || start && r == 0xFEFF {
			continue
		}
		f.Chars++
		if line == last {
			continue
		}
		last = line
		if len(f.Lines) < maxListed {
			f.Lines = append(f.Lines, line)
		} else {
			f.More = true
		}
	}
	return f
}

// Code es el nombre de un carácter: «U+202E».
func Code(r rune) string { return fmt.Sprintf("U+%04X", r) }

// EnIdioma traduce al idioma de ctx el título que MarkHTML pone a cada carácter oculto.
func EnIdioma(ctx context.Context, html string) string {
	es := `" title="` + textos.ProyectoBaseBOculto.En(idioma.ES) + " U+"
	return strings.ReplaceAll(html, es, `" title="`+textos.ProyectoBaseBOculto.T(ctx)+" U+")
}

// MarkHTML envuelve cada carácter oculto del texto de una línea ya resaltada. El carácter se queda (al copiar sale el original),
// pero aislado, para que no le dé la vuelta al resto, y el estilo le pone su código delante. Las etiquetas del HTML no se tocan.
func MarkHTML(line string) string {
	if !suspect(line) {
		return line
	}
	var b strings.Builder
	var s scan
	tag := false
	done := 0
	for i := 0; i < len(line); {
		r, n := utf8.DecodeRuneInString(line[i:])
		switch {
		case tag:
			tag = r != '>'
		case r == '<':
			tag = true
		case s.hidden(r):
			b.WriteString(line[done:i])
			code := Code(r)
			b.WriteString(`<span class="car-oculto" data-u="` + code + `" title="Carácter oculto ` + code + `">`) // idioma: no: EnIdioma lo traduce al pintar
			b.WriteString(line[i : i+n])
			b.WriteString("</span>")
			done = i + n
		}
		i += n
	}
	if done == 0 {
		return line
	}
	b.WriteString(line[done:])
	return b.String()
}

// suspect descarta de un vistazo las líneas sin nada que mirar, que son casi todas.
func suspect(line string) bool {
	for i := 0; i < len(line); i++ {
		if c := line[i]; c >= 0x80 || c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' || c == 0x7F {
			return true
		}
	}
	return false
}

// MarkLines devuelve las líneas marcadas. Si no hay nada que marcar, las mismas; si lo hay, una copia: las de entrada suelen
// estar guardadas en memoria.
func MarkLines(lines []string) []string {
	var out []string
	for i, l := range lines {
		m := MarkHTML(l)
		if m == l {
			continue
		}
		if out == nil {
			out = append([]string(nil), lines...)
		}
		out[i] = m
	}
	if out == nil {
		return lines
	}
	return out
}
