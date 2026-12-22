package issueload

// Lo que el archivo dice de sí mismo y de la gente, limpio. Ningún nombre del archivo llega a la base como nombre de una cuenta:
// sale con el prefijo «importado:», que ningún usuario ni agente de aquí puede tener.

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"jighub/internal/issuefile"
)

// Prefix va delante de todo nombre importado.
const Prefix = "importado:"

var (
	reHost = regexp.MustCompile(`^[a-z0-9.-]{1,100}$`)
	reSlug = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	reMark = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reHex  = regexp.MustCompile(`^[0-9a-fA-F]{6}$`)
)

// name deja un nombre del origen en letras, números, punto, guion y guion bajo: cabe en un `código` sin salirse y no se
// confunde con nada. Si por el camino se pierde una letra o el final, lleva detrás una huella del original: «José» y «Josè»
// siguen siendo dos.
func name(s string) string {
	s = strings.TrimPrefix(s, Prefix)
	lost := false
	out := strings.Map(func(r rune) rune {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-') {
			return r
		}
		lost = lost || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
		return '-'
	}, s)
	if len(out) > 64 {
		out, lost = out[:64], true
	}
	if out = strings.Trim(out, "-._"); out == "" {
		out = "desconocido"
	}
	if !lost {
		return out
	}
	sum := sha256.Sum256([]byte(s))
	return strings.TrimRight(out[:min(len(out), 55)], "-._") + "-" + hex.EncodeToString(sum[:4])
}

// person es el nombre con el que se guarda alguien del origen.
func person(s string) string { return Prefix + name(s) }

// origin es `máquina/organización/proyecto`, sacado del manifiesto sin fiarse de él.
func origin(src issuefile.Source) string {
	host := "otra-instalacion"
	if u, err := url.Parse(src.URL); err == nil && reHost.MatchString(strings.ToLower(u.Hostname())) {
		host = strings.ToLower(u.Hostname())
	}
	slug := func(s string) string {
		if reSlug.MatchString(s) {
			return s
		}
		return "desconocido"
	}
	return host + "/" + slug(src.Org) + "/" + slug(src.Project)
}

// line deja s en una línea sin controles ni marcas que den la vuelta al texto, de hasta n caracteres.
func line(s string, n int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}), " ")
	if r := []rune(s); len(r) > n {
		s = strings.TrimSpace(string(r[:n]))
	}
	return s
}

// multiline quita lo que la base no admite; lo demás pasa por los mismos filtros que lo escrito a mano al pintarlo.
func multiline(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""), "\r\n", "\n")
}

// oneOf devuelve s si es uno de los valores, y si no, el primero.
func oneOf(s string, values ...string) string {
	if slices.Contains(values, s) {
		return s
	}
	return values[0]
}

var epoch = time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)

// clamp deja una fecha del origen entre 1970 y ahora.
func clamp(t, now time.Time) time.Time {
	if t.Before(epoch) || t.After(now) {
		return now
	}
	return t.UTC()
}

// cycle dice si el grafo tiene una vuelta, o una cadena de más de depth saltos (0: sin tope). Sin recursión: el archivo decide la forma.
func cycle(next map[int][]int, depth int) bool {
	const (
		unseen = iota
		open
		done
	)
	state := map[int]int{}
	height := map[int]int{}
	for start := range next {
		if state[start] != unseen {
			continue
		}
		stack := []int{start}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			if state[n] == unseen {
				state[n] = open
				for _, m := range next[n] {
					switch state[m] {
					case open:
						return true
					case unseen:
						stack = append(stack, m)
					}
				}
				continue
			}
			stack = stack[:len(stack)-1]
			if state[n] == open {
				state[n] = done
				h := 0
				for _, m := range next[n] {
					h = max(h, height[m]+1)
				}
				if depth > 0 && h > depth {
					return true
				}
				height[n] = h
			}
		}
	}
	return false
}
