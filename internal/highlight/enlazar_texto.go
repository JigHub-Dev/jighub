package highlight

import (
	"html"
	"strings"
)

// LinkText envuelve en un enlace la primera aparición de text, como palabra entera, en el texto de una línea ya resaltada
// (no en sus etiquetas). Solo añade marcado propio y deja las etiquetas anidadas como estaban; si el tramo las partiría, no
// enlaza. Devuelve la línea y si enlazó.
func LinkText(line, text, class, href string) (string, bool) {
	if text == "" || len(line) > maxLinkLine {
		return line, false
	}
	// plain es el texto de la línea; from y to, dónde empieza y acaba en el HTML cada uno de sus bytes.
	var plain strings.Builder
	from, to := make([]int, 0, len(line)), make([]int, 0, len(line))
	for i := 0; i < len(line); {
		switch line[i] {
		case '<':
			end := strings.IndexByte(line[i:], '>')
			if end < 0 {
				return line, false
			}
			i += end + 1
			continue
		case '&':
			if end := strings.IndexByte(line[i:min(len(line), i+12)], ';'); end > 0 {
				s := html.UnescapeString(line[i : i+end+1])
				for range len(s) {
					from, to = append(from, i), append(to, i+end+1)
				}
				plain.WriteString(s)
				i += end + 1
				continue
			}
		}
		from, to = append(from, i), append(to, i+1)
		plain.WriteByte(line[i])
		i++
	}
	p := plain.String()
	for at := 0; ; {
		k := strings.Index(p[at:], text)
		if k < 0 {
			return line, false
		}
		k += at
		at = k + 1
		if k > 0 && wordByte(p[k-1]) || k+len(text) < len(p) && wordByte(p[k+len(text)]) {
			continue
		}
		a, b, ok := balance(line, from[k], to[k+len(text)-1])
		if !ok {
			return line, false
		}
		return line[:a] + `<a class="` + html.EscapeString(class) + `" href="` + html.EscapeString(href) + `">` + line[a:b] + `</a>` + line[b:], true
	}
}

// maxLinkLine es la línea resaltada más larga en la que se busca: una importación nunca lo es.
const maxLinkLine = 8 << 10

func wordByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// balance ensancha el tramo [a, b) sobre las etiquetas que lo rodean hasta que abra y cierre las mismas.
func balance(line string, a, b int) (int, int, bool) {
	for range 8 {
		open, closing := 0, 0 // cierres sin apertura dentro del tramo y aperturas sin cierre
		for i := a; i < b; i++ {
			if line[i] != '<' {
				continue
			}
			switch {
			case strings.HasPrefix(line[i:], "</"):
				if open > 0 {
					open--
				} else {
					closing++
				}
			default:
				open++
			}
		}
		switch {
		case open == 0 && closing == 0:
			return a, b, true
		case closing > 0: // hay que meter la apertura que queda antes
			i := strings.LastIndexByte(line[:a], '<')
			if i < 0 || strings.HasPrefix(line[i:], "</") || strings.IndexByte(line[i:a], '>') != a-i-1 {
				return 0, 0, false
			}
			a = i
		default: // y el cierre que queda después
			if !strings.HasPrefix(line[b:], "</") {
				return 0, 0, false
			}
			end := strings.IndexByte(line[b:], '>')
			if end < 0 {
				return 0, 0, false
			}
			b += end + 1
		}
	}
	return 0, 0, false
}
