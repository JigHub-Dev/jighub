package vcodigo

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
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
func textHeadline(ctx context.Context, vm TextVM) string {
	found := textos.CodigoBuscaFoundIn.T(ctx, CountIn(ctx, textos.CodigoBuscaMatches, vm.NLines), textos.CodigoBuscaFiles.T(ctx, vm.NFiles))
	switch {
	case vm.Unindexed > 0 && !vm.Slow && vm.NFiles == 0:
		return textos.CodigoBuscaPartialIndex.T(ctx)
	case vm.Partial() && vm.NFiles == 0:
		return textos.CodigoBuscaPartialUnfinished.T(ctx)
	case vm.Partial():
		return textos.CodigoBuscaPartialAtLeast.T(ctx, found)
	case vm.State == "sin":
		return textos.CodigoBuscaNoResults.T(ctx)
	case vm.Cut:
		return textos.CodigoBuscaCutAt.T(ctx, found)
	}
	return found
}

// MilesIn escribe un entero con los miles separados como se acostumbra en el idioma de quien lee.
func MilesIn(ctx context.Context, n int) string {
	if idioma.Actual(ctx) == idioma.ES {
		return MilesEs(n)
	}
	return idioma.Numero(ctx, n)
}

// CountIn es «N cosas», con los miles separados como MilesIn.
func CountIn(ctx context.Context, what idioma.Plural, n int) string {
	return strings.Replace(what.T(ctx, n), idioma.Numero(ctx, n), MilesIn(ctx, n), 1)
}

// textUnindexed dice en cuántos archivos no se buscó y por qué.
func textUnindexed(ctx context.Context, vm TextVM) string {
	files := textos.CodigoBuscaFiles.T(ctx, vm.Unindexed)
	if vm.Cut { // cortada antes de mirar todos: pueden ser más
		files = textos.CodigoBuscaAtLeastN.T(ctx, files)
	}
	out := textos.CodigoBuscaNotSearched.T(ctx, files)
	if vm.Prog.Full {
		return textos.CodigoBuscaBecauseFull.T(ctx, out)
	}
	if vm.Prog.Left > 0 {
		return textos.CodigoBuscaBecauseLimit.T(ctx, out, codesearch.MaxProjectBytes()>>20)
	}
	return textos.CodigoBuscaBecauseMissing.T(ctx, out)
}

// TextElapsed es TextElapsedIn para quien no dice el idioma.
func TextElapsed(d time.Duration) string { return TextElapsedIn(context.Background(), d) }

// TextElapsedIn es lo que tardó una búsqueda.
func TextElapsedIn(ctx context.Context, d time.Duration) string {
	if d < time.Millisecond {
		return textos.CodigoBuscaUnder1ms.T(ctx)
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
}

// LineHTML es LineHTMLIn para quien no dice el idioma.
func LineHTML(l codesearch.Line) string { return LineHTMLIn(context.Background(), l) }

// LineHTMLIn arma el HTML de una línea de resultado, sin espacios de más (la línea va en `white-space: pre`): el texto escapado y las
// coincidencias en <mark>.
func LineHTMLIn(ctx context.Context, l codesearch.Line) string {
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
		b.WriteString(`<span class="sr">` + html.EscapeString(textos.CodigoBuscaLineCut.T(ctx)) + `</span>`)
	}
	return b.String()
}
