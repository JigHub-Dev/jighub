package symbols

// El texto de una sola definición, por su nombre: para leer una función sin leer el archivo entero.

import (
	"context"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/claves"
)

const (
	maxSourceMatches = 5
	maxSourceBytes   = 64 << 10
	maxDocLines      = 60
	// tooManySecrets va en vez del texto cuando claves.RedactFile no puede taparlas una a una.
	tooManySecrets = "(no se enseña: el archivo tiene demasiadas claves para taparlas una a una)" // idioma: no: solo sale por la API y MCP
)

// Source es una definición con su texto. Start cuenta el comentario y las anotaciones que la preceden.
type Source struct {
	Symbol
	Start int
	End   int
	Text  string
	Cut   bool // el texto no cabía entero
}

// SplitName parte `Tipo.metodo` (o `Tipo::metodo`) en ámbito y nombre; con un nombre solo, el ámbito va vacío.
func SplitName(s string) (scope, name string) {
	if i := strings.LastIndexAny(s, ".:"); i >= 0 {
		return lastScope(strings.TrimRight(s[:i], ".:")), s[i+1:]
	}
	return "", s
}

// Sources devuelve las definiciones de un archivo que se llaman name (con o sin `Tipo.` delante), con su texto. Con line, la de
// esa línea o la que empieza justo antes. more: hay más de las que se devuelven.
func Sources(lang string, src []byte, name string, line int) (out []Source, more bool) {
	type res struct {
		out  []Source
		more bool
	}
	v, err := ajeno.Analizar(context.Background(), "symbols.source", len(src), ajeno.Tope, ajeno.Plazo, func() (res, error) {
		o, m := sourcesHere(lang, src, name, line)
		return res{o, m}, nil
	})
	if err != nil {
		return nil, false
	}
	return v.out, v.more
}

func sourcesHere(lang string, src []byte, name string, line int) ([]Source, bool) {
	if len(src) > MaxBytes {
		return nil, false
	}
	scope, base := SplitName(name)
	text := normalize(src)
	var found []Symbol
	for _, s := range extractHere(lang, []byte(text)) {
		if s.Name == base && (scope == "" || lastScope(s.Scope) == scope) {
			found = append(found, s)
		}
	}
	if line > 0 {
		best := -1
		for i, s := range found {
			if s.Line <= line && (best < 0 || s.Line > found[best].Line) {
				best = i
			}
		}
		if best >= 0 {
			found = found[best : best+1]
		}
	}
	more := len(found) > maxSourceMatches
	if more {
		found = found[:maxSourceMatches]
	}
	if len(found) == 0 {
		return nil, false
	}
	lines := strings.Split(text, "\n")
	ends := extenderHere(lang, []byte(text))
	// Se tapa sobre el archivo entero, sin cambiar el número de líneas: una clave PEM ocupa varias y Redact, que es para una
	// línea, además cortaría una definición larga a sus primeros 4 KiB.
	masked, whole := claves.RedactFile(text)
	safe := strings.Split(masked, "\n")
	left := maxSourceBytes
	var out []Source
	for _, s := range found {
		if s.Line < 1 || s.Line > len(lines) {
			continue
		}
		x := Source{Symbol: s, Start: docStart(lang, lines, s.Line), End: min(max(ends(s.Line), s.Line), len(lines))}
		body := tooManySecrets
		if whole {
			body = strings.Join(safe[x.Start-1:x.End], "\n")
		}
		if len(body) > left {
			body, x.Cut = strings.ToValidUTF8(body[:left], ""), true
		}
		left -= len(body)
		x.Text = body
		out = append(out, x)
	}
	return out, more
}

// docStart es la primera línea del comentario y las anotaciones pegados encima de la definición.
func docStart(lang string, lines []string, line int) int {
	var prefixes []string
	switch lang {
	case Python:
		prefixes = []string{"#", "@"}
	case Ruby, Shell:
		prefixes = []string{"#"}
	case PHP:
		prefixes = []string{"//", "#", "/*", "*"}
	case Rust:
		prefixes = []string{"//", "#[", "/*", "*"}
	case C, Cpp:
		prefixes = []string{"//", "/*", "*", "template"}
	default:
		prefixes = []string{"//", "/*", "*", "@", "["}
	}
	start := line
	for start > 1 && line-start < maxDocLines {
		t := strings.TrimSpace(lines[start-2])
		ok := false
		for _, p := range prefixes {
			if strings.HasPrefix(t, p) {
				ok = true
				break
			}
		}
		if !ok {
			break
		}
		start--
	}
	return start
}
