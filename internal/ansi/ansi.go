// Package ansi pinta como HTML el registro de una orden: los colores de terminal salen como clases, lo demás que controlaría
// una terminal se quita y el texto va escapado. El registro lo escribe cualquiera.
package ansi

import (
	"context"
	"html"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// maxSpans son los tramos con color que salen como mucho; pasados, el resto va sin color.
const maxSpans = 20_000

type style struct {
	color int // 0 sin color; 1 a 16 son los dieciséis de terminal
	bold  bool
}

func (s style) class() string {
	var out []string
	if s.color > 0 {
		out = append(out, "ansi-"+strconv.Itoa(s.color-1))
	}
	if s.bold {
		out = append(out, "ansi-b")
	}
	return strings.Join(out, " ")
}

type run struct {
	style style
	text  string
}

// apply lee los números de una secuencia «ESC[…m».
func (s *style) apply(params string) {
	nums := strings.Split(params, ";")
	for i := 0; i < len(nums); i++ {
		n, _ := strconv.Atoi(nums[i])
		switch {
		case n == 0:
			*s = style{}
		case n == 1:
			s.bold = true
		case n == 22:
			s.bold = false
		case n >= 30 && n <= 37:
			s.color = n - 30 + 1
		case n >= 90 && n <= 97:
			s.color = n - 90 + 9
		case n == 39:
			s.color = 0
		case n == 38 || n == 48: // color extendido: se consumen sus números; solo se atienden los 16 primeros
			if i+2 < len(nums) && nums[i+1] == "5" {
				if c, err := strconv.Atoi(nums[i+2]); n == 38 && err == nil && c >= 0 && c < 16 {
					s.color = c + 1
				}
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == "2" {
				i += 4
			}
		}
	}
}

// escape es lo que ocupa la secuencia que empieza en s[0] == ESC; sgr son sus números si cambia el color.
func escape(s string) (size int, sgr string, isSGR bool) {
	if len(s) < 2 {
		return len(s), "", false
	}
	switch s[1] {
	case '[': // CSI: parámetros y una letra final
		for i := 2; i < len(s) && i < 64; i++ {
			switch c := s[i]; {
			case c >= 0x40 && c <= 0x7E:
				return i + 1, s[2:i], c == 'm'
			case c < 0x20:
				return i, "", false
			}
		}
		return 2, "", false
	case ']': // OSC (títulos, enlaces): hasta BEL o ESC \; otro ESC la corta, o muchas sin cerrar costarían 4096 cada una
		for i := 2; i < len(s) && i < 4096; i++ {
			if s[i] == 0x07 {
				return i + 1, "", false
			}
			if s[i] == 0x1B {
				if i+1 < len(s) && s[i+1] == '\\' {
					return i + 2, "", false
				}
				return i, "", false
			}
			if s[i] == '\n' {
				return i, "", false
			}
		}
		return 2, "", false
	case '(', ')':
		return min(3, len(s)), "", false
	}
	return 2, "", false
}

// HTML es el registro escapado y con sus colores. Una línea reescrita con «\r» (una barra de progreso) deja solo lo último.
func HTML(log string) string {
	return HTMLContext(idioma.Con(context.Background(), string(idioma.ES)), log)
}

// HTMLContext es HTML con el aviso de que no se pudo analizar en el idioma de ctx.
func HTMLContext(ctx context.Context, log string) (out string) {
	defer ajeno.Red("ansi", func(error) { out = textos.ProyectoBaseAAnsiRegistro.T(ctx) })
	return htmlHere(log)
}

func htmlHere(log string) string {
	var out strings.Builder
	spans := 0
	lines(log, func(line []run) {
		for _, r := range line {
			class := r.style.class()
			if class == "" || spans >= maxSpans {
				out.WriteString(html.EscapeString(r.text))
				continue
			}
			spans++
			out.WriteString(`<span class="` + class + `">` + html.EscapeString(r.text) + `</span>`)
		}
	}, func() { out.WriteByte('\n') })
	return out.String()
}

// Strip es el registro sin colores ni nada de control, para quien no es una terminal.
func Strip(log string) (out string) {
	defer ajeno.Red("ansi", func(error) { out = "no se pudo analizar el registro" }) // idioma: no
	return stripHere(log)
}

func stripHere(log string) string {
	var out strings.Builder
	lines(log, func(line []run) {
		for _, r := range line {
			out.WriteString(r.text)
		}
	}, func() { out.WriteByte('\n') })
	return out.String()
}

// lines recorre el registro y entrega cada línea en tramos de un mismo estilo; end se llama en cada salto de línea.
func lines(log string, emit func([]run), end func()) {
	log = strings.ToValidUTF8(log, "\uFFFD")
	var text strings.Builder
	var line []run
	var st style
	push := func() {
		if text.Len() > 0 {
			line = append(line, run{st, text.String()})
			text.Reset()
		}
	}
	flush := func() {
		push()
		emit(line)
		line = line[:0]
	}
	for i := 0; i < len(log); {
		switch c := log[i]; {
		case c == 0x1B:
			size, params, sgr := escape(log[i:])
			if sgr {
				push()
				st.apply(params)
			}
			i += max(size, 1)
		case c == '\n':
			flush()
			end()
			i++
		case c == '\r':
			if i+1 < len(log) && log[i+1] != '\n' {
				text.Reset()
				line = line[:0]
			}
			i++
		case c < 0x20 && c != '\t' || c == 0x7F:
			i++
		default:
			r, n := utf8.DecodeRuneInString(log[i:])
			if r < 0x80 || r > 0x9F { // los controles C1 tampoco se ven
				text.WriteString(log[i : i+n])
			}
			i += n
		}
	}
	flush()
}
