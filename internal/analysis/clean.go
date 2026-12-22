package analysis

import (
	"io/fs"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Lo que se guarda de un informe pasa por aquí: texto sin control ni invisibles (ni nada que reordene lo que se ve), rutas
// que no salen del proyecto y enlaces solo http(s).

func visible(r rune, multiline bool) rune {
	switch {
	case r == '\n' || r == '\t':
		if multiline {
			return r
		}
		return ' '
	case r == '\u2028' || r == '\u2029':
		return ' '
	case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Co, r):
		return -1
	}
	return r
}

func clip(s string, max int, multiline bool) string {
	var b strings.Builder
	n := 0
	for _, r := range strings.ToValidUTF8(s, "\ufffd") {
		if n >= max {
			break
		}
		if r = visible(r, multiline); r < 0 {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// line es un texto de una línea; block, uno que puede llevar saltos.
func line(s string, max int) string  { return clip(s, max, false) }
func block(s string, max int) string { return clip(s, max, true) }

// link devuelve s si es un enlace http(s) con sitio y sin usuario; si no, vacío.
func link(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > MaxURL || s != line(s, MaxURL) || strings.ContainsAny(s, " \t\r\n\"<>\\") {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return s
}

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// cleanPath deja raw como ruta relativa del proyecto, o "" si no lo es: nada de esquemas, absolutas, «..» ni caracteres que no
// se ven. strip es el principio que quien envía dice que sobra (la carpeta del runner, el módulo de Go). uri dice que viene
// escrita como URI (con %xx).
func cleanPath(raw, strip string, uri bool) string {
	cut := func(s, prefix string) (string, bool) {
		if prefix == "" {
			return s, false
		}
		rest, found := strings.CutPrefix(s, prefix)
		// El principio que sobra acaba en una carpeta entera: «a/b» no se come la mitad de «a/bc».
		if !found || !strings.HasSuffix(prefix, "/") && rest != "" && !strings.HasPrefix(rest, "/") {
			return s, false
		}
		return strings.TrimLeft(rest, "/"), true
	}
	p, done := cut(raw, strip)
	if uri {
		decoded, err := url.PathUnescape(p)
		if err != nil {
			return ""
		}
		p = decoded
		if !done {
			if plain, err := url.PathUnescape(strip); err == nil {
				p, _ = cut(p, plain)
			}
		}
	}
	for {
		rest, found := strings.CutPrefix(p, "./")
		if !found {
			break
		}
		p = rest
	}
	if p == "." || len(p) > MaxPath || strings.Contains(p, "\\") || scheme.MatchString(p) || !fs.ValidPath(p) || p != clip(p, MaxPath, false) {
		return ""
	}
	return p
}
