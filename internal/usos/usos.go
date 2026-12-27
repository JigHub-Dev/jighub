// Package usos dice quién usa una función o un tipo de un proyecto DESDE OTROS PROYECTOS (docs/diseno/SIMBOLOS.md, «Usos desde
// otros proyectos»). No compila ni ejecuta nada: lee como texto los manifiestos (go.mod, package.json, Cargo.toml,
// pyproject.toml…) y las importaciones. Un uso es «seguro» si el proyecto que lo tiene declara la dependencia y el archivo
// importa exactamente el módulo que publica ese nombre; si falta algo de eso es «posible» y se dice qué falta. El mismo nombre
// sin ninguna importación del paquete no cuenta.
package usos

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
)

// Certeza de que lo usado es este símbolo y no otro del mismo nombre.
const (
	Sure  = "seguro"
	Maybe = "posible"
)

// Familias de lenguajes que se analizan; JavaScript y TypeScript son una.
const (
	famGo     = "go"
	famJS     = "js"
	famPython = "python"
	famRust   = "rust"
)

func familyOf(path string) string {
	switch symbols.LangOf(path) {
	case symbols.Go, symbols.Templ:
		return famGo
	case symbols.JavaScript, symbols.TypeScript:
		return famJS
	case symbols.Python:
		return famPython
	case symbols.Rust:
		return famRust
	}
	return extraFamilyOf(symbols.LangOf(path))
}

// familyLangs son los lenguajes del índice en los que se busca una familia.
func familyLangs(f string) []string {
	switch f {
	case famGo:
		return []string{symbols.Go, symbols.Templ}
	case famJS:
		return []string{symbols.JavaScript, symbols.TypeScript}
	case famPython:
		return []string{symbols.Python}
	case famRust:
		return []string{symbols.Rust}
	}
	if x := families[f]; x != nil {
		return x.langs
	}
	return nil
}

// familyExts son las extensiones de esos lenguajes (para contar lo que falta por indexar).
func familyExts(f string) []string {
	langs := familyLangs(f)
	var out []string
	for _, e := range symbols.Extensions() {
		if slices.Contains(langs, symbols.LangOf("x"+e)) {
			out = append(out, e)
		}
	}
	return out
}

// Origin es el símbolo por el que se pregunta y cómo se llega a él desde fuera de su proyecto.
type Origin struct {
	Name   string
	Kind   string
	Path   string
	Line   int
	Family string
	Member bool // método o miembro de una clase: sin tipos no se sabe de quién es la llamada
	// Package es el paquete que se importa: la ruta de importación en Go, el nombre npm, el paquete raíz de Python o el crate.
	Package string
	// Exact son los módulos desde los que consta que el nombre se publica.
	Exact []string
	// Dist es el nombre con el que se declara la dependencia en un manifiesto.
	Dist string
	// Doubt, si no está vacío, es por qué aquí nada puede ser «seguro».
	Doubt  []razon
	noteEN string // en inglés, el porqué que devolvió no

	goName    string // nombre de la cláusula package (Go)
	goModule  string // módulo de go.mod
	goInside  string // si el paquete está en internal/, solo lo importa lo que cuelga de aquí
	isDefault bool   // export default (JS)
	namedToo  bool   // y la entrada lo saca además con su nombre (JS)
	scope     string // lo que contiene la definición («Fuera.Dentro»)
	sig       string // su primera línea

	home   store.Project // el proyecto que lo define
	header string        // C y C++: la cabecera que lo declara
	word   string        // palabra del índice que delata a quien importa el paquete
}

// within dice si spec es el paquete del origen o algo de dentro.
func (o *Origin) within(spec string) bool {
	sep := "/"
	switch o.Family {
	case famPython:
		sep = "."
	case famRust:
		sep = "::"
	case famGo:
		return spec == o.Package
	}
	return spec == o.Package || strings.HasPrefix(spec, o.Package+sep)
}

func (o *Origin) exact(spec string) bool { return slices.Contains(o.Exact, spec) }

// Line es una línea de un archivo que usa el símbolo.
type Line struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// File son los usos de un archivo y la evidencia de que son de este símbolo.
type File struct {
	Path      string   `json:"path"`
	Tx        uint64   `json:"tx"` // versión del archivo
	Certainty string   `json:"certainty"`
	Imports   []Line   `json:"imports"`       // las importaciones que lo enlazan con el paquete
	Declared  string   `json:"declared_in"`   // manifiesto que declara la dependencia ("" si ninguno)
	Why       []string `json:"why,omitempty"` // por qué es «posible» y no «seguro»; en español, la web pide Reasons
	whyEN     []string
	Lines     []Line `json:"lines"` // líneas que lo usan (las primeras)
	Count     int    `json:"count"` // cuántos usos se contaron

	at []int // todas las líneas que lo usan o lo importan
}

// Reasons es Why en el idioma de ctx.
func (f File) Reasons(ctx context.Context) []string { return enIdiomas(ctx, f.Why, f.whyEN) }

// perhaps baja el archivo a «posible» por r.
func (f *File) perhaps(r razon) {
	f.Certainty, f.Why, f.whyEN = Maybe, append(f.Why, r.es), append(f.whyEN, r.en)
}

// razon es un porqué en los dos idiomas: la API y MCP leen el español y la web el de quien mira.
type razon struct{ es, en string }

var ctxES, ctxEN = idioma.Con(context.Background(), string(idioma.ES)), idioma.Con(context.Background(), string(idioma.EN))

func dice(t idioma.Texto) razon { return razon{t.En(idioma.ES), t.En(idioma.EN)} }

func dice1(t idioma.Con1[string], a string) razon { return razon{t.T(ctxES, a), t.T(ctxEN, a)} }

// no apunta en o por qué no se puede usar desde fuera y lo devuelve en español.
func (o *Origin) no(t idioma.Texto) string {
	o.noteEN = t.En(idioma.EN)
	return t.En(idioma.ES)
}

// enIdioma elige entre las dos versiones de un texto que ya trae sus datos; sin la inglesa, la española.
func enIdioma(ctx context.Context, es, en string) string {
	if en == "" || idioma.Actual(ctx) == idioma.ES {
		return es
	}
	return en
}

func enIdiomas(ctx context.Context, es, en []string) []string {
	if len(en) != len(es) || idioma.Actual(ctx) == idioma.ES {
		return es
	}
	return en
}

// maxLines son las líneas de usos que se enseñan de cada archivo, y maxImports las de importaciones.
const (
	maxLines   = 5
	maxImports = 3
)

// found junta lo hallado en un archivo mientras se analiza.
type found struct {
	lines   []string // el archivo, por líneas
	imports []int
	sure    []int // líneas de usos con importación exacta
	maybe   []int
	why     []string
	whyEN   []string
	seen    map[string][]int // lo ya buscado (search)
}

func newFound(src string) *found { return &found{lines: strings.Split(src, "\n")} }

func (f *found) doubt(r razon) {
	if r.es != "" && !slices.Contains(f.why, r.es) {
		f.why, f.whyEN = append(f.why, r.es), append(f.whyEN, r.en)
	}
}

func (f *found) imported(line int) {
	if !slices.Contains(f.imports, line) {
		f.imports = append(f.imports, line)
	}
}

func (f *found) text(n int) Line {
	if n < 1 || n > len(f.lines) {
		return Line{Line: n}
	}
	return Line{Line: n, Text: symbols.LineText(f.lines[n-1])}
}

// file cierra el análisis de un archivo. declared es el manifiesto que declara la dependencia; replaced, que el manifiesto la
// sustituye por otra cosa. Con falso el archivo no usa el símbolo.
func (f *found) file(o *Origin, declared string) (File, bool) {
	all := append(slices.Clone(f.sure), f.maybe...)
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) == 0 {
		return File{}, false
	}
	out := File{Certainty: Maybe, Declared: declared, Count: len(all), Imports: []Line{}, Lines: []Line{}}
	if declared == "" {
		f.doubt(dice(textos.CodigoBuscaDoubtNoManifest))
	}
	for _, d := range o.Doubt {
		f.doubt(d)
	}
	if len(f.sure) > 0 && len(f.why) == 0 {
		out.Certainty = Sure
	}
	if out.Certainty == Maybe {
		out.Why, out.whyEN = f.why, f.whyEN
	}
	slices.Sort(f.imports)
	out.at = append(all, f.imports...)
	for _, n := range f.imports[:min(len(f.imports), maxImports)] {
		out.Imports = append(out.Imports, f.text(n))
	}
	// Las líneas exactas van antes que las dudosas.
	shown := map[int]bool{}
	for _, list := range [][]int{f.sure, f.maybe} {
		slices.Sort(list)
		for _, n := range list {
			if len(out.Lines) < maxLines && !shown[n] {
				shown[n] = true
				out.Lines = append(out.Lines, f.text(n))
			}
		}
	}
	slices.SortFunc(out.Lines, func(a, b Line) int { return a.Line - b.Line })
	return out, true
}

// lineCounter da la línea (desde 1) del byte off de src. Cuenta desde la posición anterior, así que pedirlas en orden recorre
// el texto una vez: antes cada aparición de un nombre volvía a contar desde el principio.
func lineCounter(src string) func(off int) int {
	at, line := 0, 1
	return func(off int) int {
		off = max(min(off, len(src)), 0)
		if off >= at {
			line += strings.Count(src[at:off], "\n")
		} else {
			line -= strings.Count(src[off:at], "\n")
		}
		at = off
		return line
	}
}

// maxSearches son los nombres distintos que se buscan en un archivo: cada uno es una pasada entera, y un archivo puede importar
// miles.
const maxSearches = 500

// search recuerda lo que dio cada búsqueda en el archivo (key dice cuál): con la misma importación repetida se recorre una vez.
// Pasado el tope de búsquedas distintas, las nuevas no dan nada.
func (f *found) search(key string, find func() []int) []int {
	if lines, ok := f.seen[key]; ok {
		return lines
	}
	if len(f.seen) >= maxSearches {
		return nil
	}
	if f.seen == nil {
		f.seen = map[string][]int{}
	}
	lines := find()
	f.seen[key] = lines
	return lines
}

func isIdent(c byte) bool {
	return c == '_' || c == '$' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// maxHits acota las apariciones que se recorren de un nombre en un archivo.
const maxHits = 500

// eachWord llama a yield con la posición de cada aparición de word como identificador completo en src (ya enmascarado).
func eachWord(src, word string, yield func(off int)) {
	if word == "" {
		return
	}
	n := 0
	for off := 0; n < maxHits; {
		i := strings.Index(src[off:], word)
		if i < 0 {
			return
		}
		at := off + i
		off = at + len(word)
		if (at > 0 && isIdent(src[at-1])) || (off < len(src) && isIdent(src[off])) {
			continue
		}
		n++
		yield(at)
	}
}

// before es lo último que no es blanco antes de off ('\x00' si no hay).
func before(src string, off int) byte {
	for i := off - 1; i >= 0; i-- {
		if c := src[i]; c != ' ' && c != '\t' && c != '\n' {
			return c
		}
	}
	return 0
}

// skipSpans dice si off cae en alguno de los tramos (las propias sentencias de importación).
func inSpans(spans [][2]int, off int) bool {
	for _, s := range spans {
		if off >= s[0] && off < s[1] {
			return true
		}
	}
	return false
}

// bare son las líneas donde name aparece suelto (no como miembro de otra cosa), fuera de skip.
func bare(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		if !inSpans(skip, at) && before(masked, at) != '.' && before(masked, at) != ':' {
			out = append(out, line(at))
		}
	})
	return out
}

// members son las líneas donde name aparece como miembro (`x.name`), fuera de skip.
func members(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		if !inSpans(skip, at) && before(masked, at) == '.' {
			out = append(out, line(at))
		}
	})
	return out
}
