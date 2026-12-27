package mcpsrv

// Tope común de lo que contesta una herramienta: una respuesta gigante se come el contexto del agente o el cliente la
// rechaza. Se corta entre líneas, las marcas de texto ajeno quedan cerradas y al final se dice cómo pedir lo que sigue.

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// responseLimit son los caracteres que caben en una respuesta, sin contar el aviso de corte ni las marcas que se reponen.
const responseLimit = 100_000

// restInput la llevan las herramientas de lectura que pueden pasar de responseLimit y no tienen otra forma de pedir el resto.
type restInput struct {
	ResponseFrom int `json:"response_from,omitempty" jsonschema:"para seguir una respuesta cortada: el número que dio el aviso"`
}

func (r restInput) responseFrom() int { return r.ResponseFrom }

type restAsker interface{ responseFrom() int }

// narrowArgs son los parámetros con los que se pide menos de una vez.
var narrowArgs = []string{"limit", "cursor", "path", "paths", "lines", "from_line", "page", "offset", "max_bytes", "days"}

// sealMark reconoce las marcas en los dos idiomas en que sale un texto ajeno (issues.EnvelopeIn): grupos 1 o 2, si abre o
// cierra; grupo 3, el sello.
var sealMark = regexp.MustCompile(`(?m)^===== (?:(INICIO|FIN) DEL TEXTO AJENO|(START|END) OF OTHER PEOPLE’S TEXT) ([0-9a-f]{16}) =====$`)

// openSeals son los sellos de los tramos ajenos que siguen abiertos al final de s, por orden de apertura.
func openSeals(s string) []string {
	var open []string
	for _, m := range sealMark.FindAllStringSubmatch(s, -1) {
		if m[1] == "INICIO" || m[2] == "START" {
			open = append(open, m[3])
		} else if k := slices.Index(open, m[3]); k >= 0 {
			open = slices.Delete(open, k, k+1)
		}
	}
	return open
}

// sealIn es el idioma de las marcas del sello seal en s.
func sealIn(s, seal string) context.Context {
	for _, m := range sealMark.FindAllStringSubmatch(s, -1) {
		if m[3] == seal && m[2] != "" {
			return idioma.Con(context.Background(), string(idioma.EN))
		}
	}
	return textos.IssuesEEspanol()
}

// cutResponse deja de s lo que cabe en una respuesta desde el carácter from. more dice cómo pedir lo que sigue a partir del
// carácter que recibe.
func cutResponse(s string, from int, more func(next int) string) string {
	total := utf8.RuneCountInString(s)
	from = max(from, 0)
	if from == 0 && total <= responseLimit {
		return s
	}
	if from >= total {
		return fmt.Sprintf("No hay nada desde el carácter %d: la respuesta tiene %d.", from, total)
	}
	r := []rune(s)
	end, mid := total, false
	if end-from > responseLimit {
		end = from + responseLimit
		k := end
		for k > from+responseLimit/2 && r[k-1] != '\n' {
			k--
		}
		if r[k-1] == '\n' {
			end = k
		} else { // una sola línea enorme: se parte y se dice
			mid = true
		}
	}
	before, chunk := string(r[:from]), string(r[from:end])
	var b strings.Builder
	if from > 0 {
		// El encabezado con el sello quedó atrás: se repite, y el tramo ajeno a medias se vuelve a abrir.
		open := openSeals(before)
		seals := slices.Clone(open)
		for _, m := range sealMark.FindAllStringSubmatch(chunk, -1) {
			if !slices.Contains(seals, m[3]) {
				seals = append(seals, m[3])
			}
		}
		for _, seal := range seals {
			b.WriteString(textos.EncargoAjenoRepetido.T(sealIn(s, seal), seal) + "\n")
		}
		for _, seal := range open {
			b.WriteString(textos.EncargoAjenoInicio.T(sealIn(s, seal), seal) + "\n")
		}
	}
	b.WriteString(strings.TrimSuffix(chunk, "\n"))
	open := openSeals(before + chunk)
	for i := len(open) - 1; i >= 0; i-- {
		b.WriteString("\n" + textos.EncargoAjenoFin.T(sealIn(s, open[i]), open[i]))
	}
	if end < total {
		half := ""
		if mid {
			half = ", cortada a media línea"
		}
		fmt.Fprintf(&b, "\n[respuesta demasiado larga%s: van los caracteres %d a %d de %d. %s]", half, from+1, end, total, more(end))
	}
	return b.String()
}

// moreOf dice cómo pedir el resto de una herramienta según lo que admite su entrada.
func moreOf(in any) func(int) string {
	if _, ok := in.(restAsker); ok {
		return func(next int) string {
			return fmt.Sprintf("Para el resto, repite la misma llamada con response_from=%d", next)
		}
	}
	var has []string
	if t := reflect.TypeOf(in); t != nil && t.Kind() == reflect.Struct {
		for _, f := range reflect.VisibleFields(t) {
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if slices.Contains(narrowArgs, name) {
				has = append(has, name)
			}
		}
	}
	return func(int) string {
		if len(has) == 0 {
			return "Con esta herramienta no se puede pedir el resto: ábrelo en la web"
		}
		return "Para ver el resto, repite pidiendo menos de una vez, con " + strings.Join(has, ", ")
	}
}

// capContent pone el tope a los textos de out; in es la entrada de la llamada.
func capContent(out []mcp.Content, in any) {
	from := 0
	if r, ok := in.(restAsker); ok {
		from = r.responseFrom()
	}
	more := moreOf(in)
	for _, c := range out {
		if t, ok := c.(*mcp.TextContent); ok {
			t.Text = cutResponse(t.Text, from, more)
		}
	}
}
