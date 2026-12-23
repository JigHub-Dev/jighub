package vcodigo

import (
	"html"
	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/web/vistas/vbase"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// TextFileVM es un archivo con coincidencias, listo para pintar.
type TextFileVM struct {
	Path     string
	Dir      string
	Name     string
	Href     string
	Matches  int
	Capped   bool
	Trimmed  bool
	Short    bool // de este archivo la página enseña solo las primeras líneas (textPageBytes)
	Blocks   []codesearch.Block
	Last     *vbase.LastChange
	LastHref string // la ficha del cambio de Last
	Perma    string // enlace permanente al archivo en este @N; con #L12 apunta a una línea
	OnlyURL  string // la misma búsqueda solo en este archivo; se ofrece si no se ven todas sus líneas
}

// LineHref es el enlace permanente a una línea.
func (f TextFileVM) LineHref(n int) string { return f.Perma + "#L" + strconv.Itoa(n) }

// NamedHit es un archivo que se llama como lo buscado.
type NamedHit struct{ Path, Href string }

// TextVM es el dato de la página de búsqueda de texto.
type TextVM struct {
	vbase.Page
	Trunk     string // el tronco en el que se busca si no es principal ("" es principal)
	Base      string
	Q         string
	Pattern   string
	Regex     bool
	Case      bool
	Word      bool
	En        string // lo escrito en «en» ("" es la punta)
	Tx        uint64
	Tip       uint64
	State     string // vacio | error | indexando | sin | resultados
	ErrReason string
	ErrHint   string
	Spent     error // la búsqueda se negó por tiempo gastado: la página sale con 429 y Retry-After

	Prog       codesearch.Progress
	PollURL    string
	Files      []TextFileVM
	Facets     []Facet                 // sugerencias para acotar (code_busqueda_facetas.go)
	Defs       []DefHit                // dónde se define lo buscado, si es un identificador
	All        []codesearch.FileResult `json:"-"` // todo lo hallado, para la descarga
	Named      []NamedHit              // archivos cuya ruta lleva lo buscado (solo en la primera página)
	NamedTotal int
	NFiles     int
	NLines     int
	Cut        bool
	Slow       bool   // se cortó por plazo o por trabajo sin mirar todos los archivos
	LoginURL   string // con Slow y sin sesión: entrar y repetir la búsqueda, que dura más
	Broken     int    // archivos en los que buscar falló
	Short      bool   // algún archivo de la página sale recortado
	Unindexed  int    // archivos cuyo texto no está en el índice: no se buscó en ellos
	Behind     int    // archivos en los que agente: no se pudo comprobar: su último cambio aún no está indexado
	Pg, Pages  int
	PrevURL    string
	NextURL    string
	Considered int
	Noise      int
	Elapsed    time.Duration
	ParseHint  bool   // la consulta parece una expresión regular pero la opción está apagada
	RegexURL   string // la misma búsqueda con la opción de expresión regular
	MeaningURL string // "" sin búsqueda por significado: no se ofrece
	// AskedMeaning: se pidió «Por significado», no la hay y se llegó aquí en su lugar.
	AskedMeaning bool
	Examples     []TextExample
	Unknown      []string
}

// TextExample es una búsqueda de ejemplo que se puede probar con un clic.
type TextExample struct {
	Label string
	Note  string
	Href  string
}

// textParams arma la dirección de una búsqueda de texto con las mismas opciones.
func (vm TextVM) TextURL(q string, page int) string {
	v := url.Values{"modo": {"texto"}}
	if q != "" {
		v.Set("q", q)
	}
	if vm.Regex {
		v.Set("re", "1")
	}
	if vm.Case {
		v.Set("may", "1")
	}
	if vm.Word {
		v.Set("pal", "1")
	}
	if vm.En != "" {
		v.Set("en", vm.En)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if vm.Trunk != "" {
		v.Set("tronco", vm.Trunk)
	}
	return vm.Base + "/buscar?" + v.Encode()
}

// point escribe un @N del tronco en el que se busca.
func (vm TextVM) point(n uint64) string { return escritura.Point(vm.Trunk, n) }

// principalURL es la misma búsqueda en la punta de principal.
func (vm TextVM) principalURL() string {
	c := vm
	c.Trunk, c.En = "", ""
	return c.TextURL(vm.Q, 1)
}

// textURLWith es la misma búsqueda con la expresión regular encendida o apagada.
func (vm TextVM) TextURLWith(q string, regex bool) string {
	c := vm
	c.Regex = regex
	return c.TextURL(q, 1)
}

// pollURL es la dirección que el sondeo de «indexando» vuelve a pedir (el mismo estado, como fragmento).
func (vm TextVM) PollURLV(r *http.Request) string {
	v := r.URL.Query()
	v.Set("parcial", "1")
	return vm.Base + "/buscar?" + v.Encode()
}

// milesEs escribe un entero con espacio fino no separable entre miles (1 000).
func MilesEs(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString("\u00a0")
		}
		b.WriteRune(r)
	}
	return b.String()
}

// partial dice que no se terminó de buscar: lo que se enseña puede no ser todo.
func (vm TextVM) Partial() bool { return vm.Slow || vm.Broken > 0 || vm.Behind > 0 || vm.Unindexed > 0 }

// textHeadline es el titular del resumen: cuántas coincidencias (líneas) y en cuántos archivos.
func textHeadline(vm TextVM) string {
	found := MilesEs(vm.NLines) + " " + vbase.PluralWord(vm.NLines, "coincidencia", "coincidencias") + " en " + vbase.Plural(vm.NFiles, "archivo", "archivos")
	switch {
	case vm.Unindexed > 0 && !vm.Slow && vm.NFiles == 0:
		return "Resultado parcial: no se buscó en todos los archivos"
	case vm.Partial() && vm.NFiles == 0:
		return "Resultado parcial: la búsqueda no terminó"
	case vm.Partial():
		return "Resultado parcial: ≥ " + found
	case vm.State == "sin":
		return "Sin coincidencias"
	case vm.Cut:
		return "≥ " + found + " (la búsqueda se cortó)"
	}
	return found
}

// textUnindexed dice en cuántos archivos no se buscó y por qué.
func textUnindexed(vm TextVM) string {
	out := "No se buscó en "
	if vm.Cut { // cortada antes de mirar todos: pueden ser más
		out += "al menos "
	}
	out += vbase.Plural(vm.Unindexed, "archivo", "archivos")
	if vm.Prog.Full {
		return out + " porque el índice de búsqueda de esta instalación está lleno y no admite proyectos nuevos. Para buscar en todo, descarga el proyecto."
	}
	if vm.Prog.Left > 0 {
		return out + " porque el índice de búsqueda guarda como mucho " + strconv.FormatInt(codesearch.MaxProjectBytes()>>20, 10) +
			" MiB de texto por proyecto. Para buscar en todo, descarga el proyecto."
	}
	return out + " porque su texto no estaba en el índice. Vuelve a buscar."
}

func TextElapsed(d time.Duration) string {
	if d < time.Millisecond {
		return "menos de 1 ms"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
}

// lineHTML arma el HTML de una línea de resultado, sin espacios de más (la línea va en `white-space: pre`): el texto escapado y las
// coincidencias en <mark>.
func LineHTML(l codesearch.Line) string {
	var b strings.Builder
	if l.CutL {
		b.WriteString(`<span class="busq-elipsis" aria-hidden="true">…</span>`)
	}
	for _, seg := range l.Segments() {
		if seg.Hit {
			b.WriteString("<mark>")
			b.WriteString(html.EscapeString(seg.Text))
			b.WriteString("</mark>")
		} else {
			b.WriteString(html.EscapeString(seg.Text))
		}
	}
	if l.CutR {
		b.WriteString(`<span class="busq-elipsis" aria-hidden="true">…</span>`)
	}
	if l.Cut {
		b.WriteString(`<span class="sr"> (línea recortada)</span>`)
	}
	return b.String()
}
