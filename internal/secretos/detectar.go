package secretos

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Hallazgo es algo que parece una clave o una contraseña en un texto. No lleva el valor.
type Hallazgo struct {
	Tipo  string // el ID del formato: aws, github, private-key, password…
	Linea int    // desde 1
	Hasta int    // la última línea que ocupa: una clave privada, varias
}

// Nombre es el tipo en español: «Token de GitHub». Para enseñarlo en el idioma de quien mira, NombreTexto.
func (h Hallazgo) Nombre() string { return h.NombreTexto().En(idioma.ES) }

// NombreTexto es el tipo como lo ve la persona, en los dos idiomas.
func (h Hallazgo) NombreTexto() idioma.Texto {
	if f := Por(h.Tipo); f != nil {
		return f.Nombre
	}
	return textos.CuentasTokensClave
}

// Parece es el tipo dentro de una frase, en español: «un token de GitHub».
func (h Hallazgo) Parece() string { return h.PareceTexto().En(idioma.ES) }

// PareceTexto es Parece en los dos idiomas.
func (h Hallazgo) PareceTexto() idioma.Texto {
	if f := Por(h.Tipo); f != nil {
		return f.Parece
	}
	return textos.CuentasTokensUnaClave
}

// Detectar es todo lo que parece una clave en el contenido de un archivo, en el orden en que aparece. La ruta decide las
// excepciones (las contraseñas de pruebas y documentación no cuentan); vacía si el texto no es de un archivo. No mira
// tamaños ni si es binario: eso lo decide quien llama. Los nombres de archivo van aparte (NombreSensible). salvo, si no es
// nil, quita los hallazgos cuyo valor exime.
func Detectar(ruta string, texto []byte, salvo ...func(valor string) bool) []Hallazgo {
	text := string(texto)
	return findings(text, exempt(text, spans(ruta, text), salvo))
}

func exempt(text string, found []span, except []func(string) bool) []span {
	for _, skip := range except {
		if skip != nil {
			found = slices.DeleteFunc(found, func(s span) bool { return skip(s.value(text)) })
		}
	}
	return found
}

// Nuevos es lo que Detectar encuentra en ahora y no estaba en antes (nil: el archivo es nuevo). Una clave se compara por su
// texto; una privada, por el bloque entero: la cabecera es igual en todas y lo secreto va debajo, así que cambiar cualquier
// línea de dentro cuenta.
func Nuevos(ruta string, antes, ahora []byte, salvo ...func(valor string) bool) []Hallazgo {
	// Las que ya estaban se juntan una vez: buscar cada una en el archivo de antes costaría su tamaño por cada hallazgo.
	old := string(antes)
	had := map[string]bool{}
	for _, s := range spans(ruta, old) {
		had[s.value(old)] = true
	}
	now := string(ahora)
	found := spans(ruta, now)
	found = slices.DeleteFunc(found, func(s span) bool { return had[s.value(now)] })
	return findings(now, exempt(now, found, salvo))
}

// span es dónde está un hallazgo en el texto: text[ini:end] es lo que lo distingue y no sale de este paquete.
type span struct {
	f        *Formato
	ini, end int
}

func (s span) value(text string) string {
	v := text[s.ini:s.end]
	if s.f.ID == privateKey {
		return strings.ReplaceAll(v, "\r\n", "\n")
	}
	return v
}

// spans junta lo que encuentra cada formato, por orden de aparición. Una contraseña escrita que ya es un token o una
// dirección reconocida no se cuenta dos veces. De una clave privada el tramo es el bloque entero, desde la cabecera.
func spans(p, text string) []span {
	var firm, loose []span
	lower := ""
	for _, f := range Formatos {
		if !f.Aplica(p) {
			continue
		}
		f.search(p, text, -1, &lower, func(start, ini, end int) bool {
			switch f.ID {
			case password:
				loose = append(loose, span{f, ini, end})
			case privateKey:
				firm = append(firm, span{f, start, end})
			default:
				firm = append(firm, span{f, ini, end})
			}
			return true
		})
	}
	byStart := func(a, b span) int { return cmp.Compare(a.ini, b.ini) }
	slices.SortStableFunc(firm, byStart)
	limit := len(text) // donde empieza la clave privada siguiente
	for i := len(firm) - 1; i >= 0; i-- {
		if firm[i].f.ID != privateKey {
			continue
		}
		if head := keyHead.FindStringIndex(text[firm[i].ini:]); head != nil {
			firm[i].end = keyBlockEnd(text[:limit], firm[i].ini+head[1])
		}
		limit = firm[i].ini
	}
	out := slices.Clone(firm)
	for _, s := range loose {
		i, _ := slices.BinarySearchFunc(firm, s.end, func(x span, at int) int { return cmp.Compare(x.ini, at) })
		if i == 0 || firm[i-1].end <= s.ini {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, byStart)
	return out
}

func findings(text string, found []span) []Hallazgo {
	if len(found) == 0 {
		return nil
	}
	out := make([]Hallazgo, len(found))
	line, done := 1, 0
	for i, s := range found {
		line += strings.Count(text[done:s.ini], "\n")
		done = s.ini
		out[i] = Hallazgo{Tipo: s.f.ID, Linea: line, Hasta: line + strings.Count(text[s.ini:s.end], "\n")}
	}
	return out
}

var (
	keyHead = regexp.MustCompile(pemBegin)
	keyEnd  = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`)
	// keyBody es una línea de dentro de una clave: base64, vacía o una cabecera de PEM o PGP, suelta o entre comillas.
	keyBody = regexp.MustCompile("^[ \t]*[\"'`]?(?:[A-Za-z0-9+/=]*|(?:Proc-Type|DEK-Info|Version|Comment|MessageID|Hash|Charset): [^\r\n]*)" +
		"(?:\\\\r|\\\\n)*[\"'`]?[ \t]*[+,;\\\\]?[ \t]*\r?$")
)

// keyBlockEnd es dónde acaba el bloque cuya cabecera termina en from: tras su línea END o, si no la tiene, tras la última
// línea seguida que parece de una clave.
func keyBlockEnd(text string, from int) int {
	if end := keyEnd.FindStringIndex(text[from:]); end != nil {
		return from + end[1]
	}
	end := len(text)
	if n := strings.IndexByte(text[from:], '\n'); n >= 0 {
		end = from + n
	}
	for end < len(text) {
		line := text[end+1:]
		if n := strings.IndexByte(line, '\n'); n >= 0 {
			line = line[:n]
		}
		if !keyBody.MatchString(line) {
			break
		}
		end += 1 + len(line)
	}
	return end
}
