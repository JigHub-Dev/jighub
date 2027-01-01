package zoom

// El nombre por defecto de un capítulo: la frase entera de su pedido principal o, si no hay pedidos, de la tarea que más cambios
// reunió, cuando destaca claramente. No se juntan palabras sueltas: sin una frase que destaque, la pantalla pone la fecha y la parte.

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// Destaca la frase que reúne al menos este tanto por ciento del capítulo y vez y media lo que la siguiente.
	fraseMinima = 10
	// largoFrase son los caracteres que caben en un nombre.
	largoFrase = 70
)

func fraseDe(slug string, cap *Capitulo, c []cambio) string {
	n := map[string]int{}
	if cap.NPedidos > 0 {
		for _, g := range cap.Grupos {
			if g.Clase == ClasePedido {
				n[g.Titulo] += len(g.Cambios)
			}
		}
	} else {
		for _, x := range c {
			if x.tarea != "" {
				n[x.tarea]++
			}
		}
	}
	if len(n) == 0 {
		return ""
	}
	orden := slices.SortedFunc(maps.Keys(n), func(a, b string) int { return cmp.Or(cmp.Compare(n[b], n[a]), strings.Compare(a, b)) })
	v, segunda := n[orden[0]], 0
	if len(orden) > 1 {
		segunda = n[orden[1]]
	}
	if v*100 < len(c)*fraseMinima || v*2 < segunda*3 {
		return ""
	}
	return recortar(slug, orden[0])
}

var (
	entreParentesis = regexp.MustCompile(`\s*\([^()]*\)`)
	// Una sola palabra y dos puntos al principio es la herramienta o el archivo: «jh:», «API/MCP:», «309:», «docs/API.md:».
	prefijo = regexp.MustCompile(`^[\p{L}\p{N}_./+-]+:\s+`)
	// Lo que no puede quedar al final de una frase cortada.
	colgantes = map[string]bool{"a": true, "al": true, "con": true, "de": true, "del": true, "el": true, "en": true, "la": true,
		"las": true, "lo": true, "los": true, "o": true, "para": true, "por": true, "que": true, "sin": true, "su": true, "un": true,
		"una": true, "y": true, "and": true, "for": true, "in": true, "of": true, "on": true, "or": true, "the": true, "to": true, "with": true}
)

// recortar deja una tarea o un título como nombre: sin lo que va entre paréntesis ni el prefijo de herramienta, la primera frase y,
// si no cabe, hasta una coma o hasta una palabra entera.
func recortar(slug, s string) string {
	s = strings.Join(strings.Fields(entreParentesis.ReplaceAllString(s, "")), " ")
	if m := prefijo.FindString(s); m != "" && len(strings.Fields(s[len(m):])) >= 3 {
		s = s[len(m):]
	}
	for _, corte := range []string{". ", "; ", " — "} {
		s, _, _ = strings.Cut(s, corte)
	}
	if utf8.RuneCountInString(s) > largoFrase {
		cabe := string([]rune(s)[:largoFrase+1])
		if i := strings.LastIndexAny(cabe, ",:"); i >= largoFrase/2 {
			s = cabe[:i]
		} else {
			palabras := strings.Fields(cabe[:max(strings.LastIndexByte(cabe, ' '), 0)])
			for len(palabras) > 0 && colgantes[strings.ToLower(palabras[len(palabras)-1])] {
				palabras = palabras[:len(palabras)-1]
			}
			if len(palabras) == 0 {
				return ""
			}
			s = strings.TrimRight(strings.Join(palabras, " "), ",:") + "…"
		}
	}
	s = strings.Trim(s, " .,:;—-")
	if primera, _, _ := strings.Cut(s, " "); primera == slug {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
