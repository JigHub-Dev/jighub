package terminal

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Los fallos de jh están escritos en español; a quien no tiene el sistema en español se le dicen en inglés al imprimirlos.
// El servidor hace lo suyo con sus mensajes: se le pide con Accept-Language (red.go).

type claveIngles struct{}

// hablaIngles mira el idioma del sistema: decide la primera variable que tenga algo. Si no dice ni español ni inglés, o no
// hay ninguna, vale porDefecto.
func hablaIngles(variable func(string) string, porDefecto bool) bool {
	for _, nombre := range []string{"JH_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := variable(nombre); v != "" {
			v = strings.ToLower(v)
			return strings.HasPrefix(v, "en") || porDefecto && !strings.HasPrefix(v, "es")
		}
	}
	return porDefecto
}

type errorForma struct {
	en             string
	entera, inicio *regexp.Regexp // inicio: la frase seguida de otras
	citado         []bool         // va entre comillas: es de quien lo escribió y no se toca
	letras         int
}

var errorMarca = regexp.MustCompile(`%[sd%]`)

var errorFijos = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, f := range errorFrases {
		if !strings.Contains(f[1], "%") {
			out[f[1]] = f[0]
		}
	}
	return out
})

// errorFormas pone delante las de más texto propio, para que un %s no se trague lo que otra forma sí reconoce.
var errorFormas = sync.OnceValue(func() []errorForma {
	var out []errorForma
	for _, f := range errorFrases {
		if !strings.Contains(f[1], "%") {
			continue
		}
		var b strings.Builder
		forma := errorForma{en: f[0]}
		ultimo := 0
		for _, m := range errorMarca.FindAllStringIndex(f[1], -1) {
			b.WriteString(regexp.QuoteMeta(f[1][ultimo:m[0]]))
			forma.letras += m[0] - ultimo
			ultimo = m[1]
			switch f[1][m[0]:m[1]] {
			case "%%":
				b.WriteString("%")
				continue
			case "%d":
				b.WriteString(`(\d+)`)
			default:
				b.WriteString(`(.+?)`)
			}
			antes := f[1][:m[0]]
			forma.citado = append(forma.citado, strings.HasSuffix(antes, "«") || strings.HasSuffix(antes, "“"))
		}
		cola := f[1][ultimo:]
		forma.letras += len(cola)
		b.WriteString(regexp.QuoteMeta(cola))
		cuerpo := b.String()
		forma.entera = regexp.MustCompile(`(?s)^` + cuerpo + `$`)
		if strings.HasSuffix(cola, ".") || strings.HasSuffix(cola, ")") {
			forma.inicio = regexp.MustCompile(`(?s)^` + cuerpo + `(?:[ \n]|$)`)
		}
		out = append(out, forma)
	}
	slices.SortStableFunc(out, func(a, b errorForma) int { return cmp.Compare(b.letras, a.letras) })
	return out
})

// errorEnIngles es el mensaje de un fallo en inglés. Lo que no reconoce se queda como está.
func errorEnIngles(msg string) string {
	// Lo que sigue a «Uso:» es la ayuda de la orden.
	if antes, despues, ok := strings.Cut(msg, "\nUso: "); ok {
		return errorTraducido(antes, 0) + "\nUsage: " + despues
	}
	return errorTraducido(msg, 0)
}

func errorTraducido(s string, hondo int) string {
	if en, ok := errorFijos()[s]; ok {
		return en
	}
	if hondo > 4 || len(s) < 6 {
		return s
	}
	// Las pistas van detrás del fallo: se apartan antes de que un %s de delante se las lleve.
	for i := 1; i < len(s); i++ {
		if (s[i-1] == ' ' || s[i-1] == '\n') && empiezaFrase(s[i:]) {
			if en, ok := errorFijos()[s[i:]]; ok {
				return errorTraducido(s[:i-1], hondo+1) + s[i-1:i] + en
			}
		}
	}
	for _, f := range errorFormas() {
		if m := f.entera.FindStringSubmatch(s); m != nil {
			return f.escribir(m, hondo)
		}
	}
	// Varias frases seguidas: se reconocen de una en una desde el principio.
	for i := 1; i < len(s); i++ {
		if (s[i] != ' ' && s[i] != '\n') || (s[i-1] != '.' && s[i-1] != '?') {
			continue
		}
		if en, ok := errorFijos()[s[:i]]; ok {
			return en + s[i:i+1] + errorTraducido(s[i+1:], hondo+1)
		}
	}
	for _, f := range errorFormas() {
		if f.inicio == nil {
			continue
		}
		if m := f.inicio.FindStringSubmatch(s); m != nil && len(m[0]) < len(s) {
			return f.escribir(m, hondo) + s[len(m[0])-1:len(m[0])] + errorTraducido(s[len(m[0]):], hondo+1)
		}
	}
	return s
}

// empiezaFrase distingue una frase entera del final de otra.
func empiezaFrase(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r) || r == '¿'
}

func (f errorForma) escribir(m []string, hondo int) string {
	var b strings.Builder
	ultimo, n := 0, 0
	for _, v := range errorMarca.FindAllStringIndex(f.en, -1) {
		b.WriteString(f.en[ultimo:v[0]])
		ultimo = v[1]
		if f.en[v[0]:v[1]] == "%%" {
			b.WriteString("%")
			continue
		}
		dato := m[n+1]
		if !f.citado[n] {
			dato = errorTraducido(dato, hondo+1)
		}
		b.WriteString(dato)
		n++
	}
	b.WriteString(f.en[ultimo:])
	return b.String()
}
