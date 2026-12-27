package debilitadas

import "strings"

// sintaxis es cómo escribe un lenguaje sus comentarios y cadenas.
type sintaxis struct {
	linea   []string    // comienzos de comentario de línea
	bloque  [][2]string // comentarios de varias líneas
	cadenas []string    // comillas, las largas primero: `"""` antes que `"`
	crudas  []string    // de ellas, las que no escapan con \
	// plantillas: `${…}` dentro de `…` es código (JavaScript).
	plantillas bool
	// regex: /…/ es una expresión regular donde no puede ser una división (JavaScript, Ruby).
	regex bool
	// letra: ' solo abre una cadena si es un carácter: en Rust también marca tiempos de vida.
	letra bool
}

var comoC = sintaxis{linea: []string{"//"}, bloque: [][2]string{{"/*", "*/"}}, cadenas: []string{`"`, `'`}}

// limpiar deja en blanco los comentarios y lo de dentro de las cadenas, sin mover ninguna posición ni salto de línea. Las
// comillas se quedan.
func limpiar(src string, s sintaxis) string {
	out := []byte(src)
	blanco := func(a, b int) {
		for i := a; i < min(b, len(out)); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	for i := 0; i < len(src); {
		rest := src[i:]
		if fin, ok := prefijo(rest, s.bloque); ok {
			n := strings.Index(rest[2:], fin)
			if n < 0 {
				n = len(rest)
			} else {
				n += 2 + len(fin)
			}
			blanco(i, i+n)
			i += n
			continue
		}
		if alguno(rest, s.linea) != "" {
			n := strings.IndexByte(rest, '\n')
			if n < 0 {
				n = len(rest)
			}
			blanco(i, i+n)
			i += n
			continue
		}
		if q := alguno(rest, s.cadenas); q != "" {
			if q == "'" && s.letra && !esLetra(rest) {
				i++
				continue
			}
			j := finCadena(src, i+len(q), q, s)
			blanco(i+len(q), j-len(q))
			i = max(j, i+1)
			continue
		}
		if s.regex && src[i] == '/' && puedeRegex(out[:i]) {
			if j := finRegex(src, i+1); j > 0 {
				blanco(i+1, j-1)
				i = j
				continue
			}
		}
		i++
	}
	return string(out)
}

func prefijo(s string, pares [][2]string) (fin string, ok bool) {
	for _, p := range pares {
		if strings.HasPrefix(s, p[0]) {
			return p[1], true
		}
	}
	return "", false
}

func alguno(s string, prefixes []string) string {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return p
		}
	}
	return ""
}

func esLetra(s string) bool {
	if len(s) > 2 && s[1] == '\\' {
		return true
	}
	// un carácter de hasta 4 bytes entre comillas
	i := strings.IndexByte(s[1:min(len(s), 6)], '\'')
	return i > 0
}

// finCadena devuelve la posición siguiente a la comilla que cierra; las de una sola comilla acaban también con la línea.
func finCadena(src string, i int, q string, s sintaxis) int {
	cruda := alguno(q, s.crudas) == q
	variasLineas := len(q) > 1 || q == "`"
	for i < len(src) {
		switch {
		case src[i] == '\\' && !cruda:
			i += 2
			continue
		case strings.HasPrefix(src[i:], q):
			return i + len(q)
		case src[i] == '\n' && !variasLineas:
			return i + len(q) // sin cerrar: no se come el resto del archivo
		case s.plantillas && q == "`" && strings.HasPrefix(src[i:], "${"):
			depth := 0
			for i++; i < len(src); i++ {
				if c := src[i]; c == '{' {
					depth++
				} else if c == '}' {
					if depth--; depth == 0 {
						break
					}
				} else if c == '"' || c == '\'' || c == '`' {
					i = finCadena(src, i+1, string(c), s) - 1
				}
			}
		}
		i++
	}
	return len(src)
}

// puedeRegex dice si tras antes una / empieza una expresión regular y no divide.
func puedeRegex(antes []byte) bool {
	for i := len(antes) - 1; i >= 0; i-- {
		switch antes[i] {
		case ' ', '\t', '\r':
		case '(', ',', '=', ':', '[', '!', '&', '|', '?', '{', '}', ';', '\n', '~':
			return true
		default:
			return strings.HasSuffix(string(antes[:i+1]), "return")
		}
	}
	return true
}

func finRegex(src string, i int) int {
	clase := false
	for ; i < len(src) && src[i] != '\n'; i++ {
		switch src[i] {
		case '\\':
			i++
		case '[':
			clase = true
		case ']':
			clase = false
		case '/':
			if !clase {
				return i + 1
			}
		}
	}
	return -1
}
