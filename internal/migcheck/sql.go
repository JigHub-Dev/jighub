package migcheck

import (
	"regexp"
	"strings"
)

// Lector mínimo de SQL de PostgreSQL: parte la sección «Up» de una migración en sentencias y cada una en piezas, saltando
// comentarios y sin dejarse engañar por cadenas, identificadores entre comillas ni bloques `$$`.

type clase int

const (
	palabra clase = iota // identificador o palabra clave sin comillas
	citada               // identificador entre comillas dobles
	cadena               // literal entre comillas simples
	dolar                // cuerpo entre $$ … $$
	signo                // ( ) , . y demás
)

type pieza struct {
	clase clase
	texto string
}

type sentencia struct {
	piezas []pieza
	linea  int
	marca  string // "compatible" o "corte", del comentario `-- jighub:<marca>: <razón>` que la precede
	razon  string
}

var reMarca = regexp.MustCompile(`^\s*jighub:(compatible|corte):\s*(\S.*?)\s*$`)

var reDolar = regexp.MustCompile(`^\$[A-Za-z_]*\$`)

// seccionUp devuelve las líneas de la sección `-- +goose Up`; las de fuera salen en blanco para conservar los números de línea.
func seccionUp(src string) string {
	lines := strings.Split(src, "\n")
	up := false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "-- +goose Up") {
			up = true
		} else if strings.HasPrefix(t, "-- +goose Down") {
			up = false
		}
		if !up {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

func partir(src string) []sentencia {
	var (
		out   []sentencia
		cur   sentencia
		linea = 1
	)
	add := func(c clase, texto string) {
		if len(cur.piezas) == 0 {
			cur.linea = linea
		}
		cur.piezas = append(cur.piezas, pieza{c, texto})
	}
	cerrar := func() {
		if len(cur.piezas) > 0 {
			out = append(out, cur)
			cur = sentencia{}
		}
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\n':
			linea++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(src[i:], "--"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				end = len(src) - i
			}
			// La marca vale para la sentencia que viene, no para la que se está leyendo.
			if m := reMarca.FindStringSubmatch(src[i+2 : i+end]); m != nil && len(cur.piezas) == 0 {
				cur.marca, cur.razon = m[1], m[2]
			}
			i += end
		case strings.HasPrefix(src[i:], "/*"):
			depth := 0
			for i < len(src) {
				switch {
				case strings.HasPrefix(src[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(src[i:], "*/"):
					depth--
					i += 2
				default:
					if src[i] == '\n' {
						linea++
					}
					i++
				}
				if depth == 0 {
					break
				}
			}
		case c == '\'' || c == '"':
			j := i + 1
			var b strings.Builder
			for j < len(src) {
				if src[j] == c {
					if j+1 < len(src) && src[j+1] == c { // comilla doblada
						b.WriteByte(c)
						j += 2
						continue
					}
					break
				}
				b.WriteByte(src[j])
				j++
			}
			if c == '\'' {
				add(cadena, b.String())
			} else {
				add(citada, b.String())
			}
			linea += strings.Count(src[i:min(j+1, len(src))], "\n")
			i = j + 1
		case c == '$' && reDolar.MatchString(src[i:]):
			tag := reDolar.FindString(src[i:])
			body := src[i+len(tag):]
			end := strings.Index(body, tag)
			if end < 0 {
				end = len(body)
			}
			add(dolar, body[:end])
			n := min(len(tag)*2+end, len(src)-i)
			linea += strings.Count(src[i:i+n], "\n")
			i += n
		case esLetra(c):
			j := i
			for j < len(src) && (esLetra(src[j]) || src[j] == '$') {
				j++
			}
			add(palabra, src[i:j])
			i = j
		case c == ';':
			cerrar()
			i++
		default:
			add(signo, string(c))
			i++
		}
	}
	cerrar()
	return out
}

func esLetra(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// lector avanza por las piezas de una sentencia (o de una de las acciones de un ALTER TABLE).
type lector struct {
	p []pieza
	i int
}

func (l *lector) fin() bool { return l.i >= len(l.p) }

func (l *lector) es(n int, palabraClave string) bool {
	k := l.i + n
	return k < len(l.p) && l.p[k].clase == palabra && strings.EqualFold(l.p[k].texto, palabraClave)
}

// come consume las palabras clave dadas si vienen seguidas.
func (l *lector) come(palabras ...string) bool {
	for n, w := range palabras {
		if !l.es(n, w) {
			return false
		}
	}
	l.i += len(palabras)
	return true
}

// nombre consume `[esquema.]nombre` y devuelve el nombre en minúsculas (tal cual si va entre comillas).
func (l *lector) nombre() string {
	out := ""
	for !l.fin() {
		p := l.p[l.i]
		switch p.clase {
		case palabra:
			out = strings.ToLower(p.texto)
		case citada:
			out = p.texto
		default:
			return out
		}
		l.i++
		if l.i < len(l.p) && l.p[l.i].clase == signo && l.p[l.i].texto == "." {
			l.i++
			continue
		}
		break
	}
	return out
}

// contiene dice si las palabras aparecen seguidas en lo que queda.
func (l *lector) contiene(palabras ...string) bool {
	for n := l.i; n < len(l.p); n++ {
		if (&lector{p: l.p, i: n}).come(palabras...) {
			return true
		}
	}
	return false
}

// acciones parte lo que queda por las comas que no están entre paréntesis.
func (l *lector) acciones() []*lector {
	var out []*lector
	depth, ini := 0, l.i
	for k := l.i; k < len(l.p); k++ {
		if l.p[k].clase != signo {
			continue
		}
		switch l.p[k].texto {
		case "(", "[":
			depth++
		case ")", "]":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, &lector{p: l.p[ini:k]})
				ini = k + 1
			}
		}
	}
	return append(out, &lector{p: l.p[ini:]})
}
