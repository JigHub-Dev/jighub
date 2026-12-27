package usos

// Las familias de lenguajes que se analizan además de Go, JavaScript/TypeScript, Python y Rust. Cada una dice cómo se llama
// desde fuera lo que define un proyecto (origin), cómo se reconoce su uso en otro (analyzer) y qué trae de fuera un archivo
// (external, brought). Todo se lee como texto, con comentarios y cadenas en blanco: nada del proyecto se compila ni se ejecuta.

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

// family es una de esas familias.
type family struct {
	langs     []string
	manifests []string // nombres de manifiesto, en minúsculas
	like      []string // y patrones LIKE de nombres en minúsculas
	mayImport []string // sin ninguna de estas palabras un archivo no trae nada de fuera
	// origin completa o (paquete, módulos, dependencia). Devuelve por qué no se puede usar desde fuera ("" si se puede).
	origin func(o *Origin, manifests []manifest, defSrc string) string
	// analyzer prepara cómo se mira un archivo del proyecto p. Es nil si lo que p tiene con ese nombre es lo suyo.
	analyzer func(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error)
	// external llama a add con los nombres de un archivo (masked, con comentarios y cadenas en blanco) que vienen de fuera.
	external func(src, masked string, add func(string), members func(prefix, sep string))
	// brought llama a mark con el nombre en origen y el tramo de cada importación que trae name.
	brought func(masked, name string, mark func(orig string, from, to int))
	// public descarta lo que seguro que nadie puede usar desde fuera.
	public func(file, name, scope string) bool
}

// families son esas familias por su clave.
var families = map[string]*family{
	famC:      &cFamily,
	famDotnet: &dotnetFamily,
	famJVM:    &jvmFamily,
	famPHP:    &phpFamily,
	famRuby:   &rubyFamily,
	famSwift:  &swiftFamily,
}

// extraOrder son sus claves en orden fijo.
var extraOrder = slices.Sorted(maps.Keys(families))

// allFamilies son todas las familias que se analizan.
func allFamilies() []string { return append([]string{famGo, famJS, famPython, famRust}, extraOrder...) }

// Analyzes dice si de los archivos de ese nombre se saben los usos y las definiciones en otros proyectos.
func Analyzes(path string) bool { return familyOf(path) != "" }

// Analyzed son los lenguajes analizados, para decirlo en un aviso.
const Analyzed = "Go (y templ), TypeScript, JavaScript, Python, Rust, Java, Kotlin, C#, Ruby, PHP, C, C++ y Swift" // idioma: no

func extraFamilyOf(lang string) string {
	for _, k := range extraOrder {
		if slices.Contains(families[k].langs, lang) {
			return k
		}
	}
	return ""
}

// word es la palabra del índice que delata a quien importa el paquete: con ella van esos archivos delante.
func (o *Origin) hint() string {
	switch {
	case o.word != "":
		return o.word
	case o.Family == famGo:
		return o.goName
	}
	return o.Package
}

// importKey es la clave con la que el índice apunta quién importa el paquete de o ("" si de su lenguaje no se apunta).
func (o *Origin) importKey() string {
	if o.Package == "" {
		return ""
	}
	switch o.Family {
	case famGo:
		return symbols.ImportKey(symbols.Go, o.Package)
	case famJS:
		return symbols.ImportKey(symbols.JavaScript, o.Package)
	case famPython:
		return symbols.ImportKey(symbols.Python, o.Package)
	}
	return ""
}

// ancestor dice si la carpeta del manifiesto está por encima del archivo (o es la suya).
func ancestor(manifestPath, file string) bool {
	i := strings.LastIndexByte(manifestPath, '/')
	return i < 0 || strings.HasPrefix(file, manifestPath[:i+1])
}

// maskedSource es un archivo normalizado y el mismo con comentarios y cadenas en blanco.
func maskedSource(path, raw string) (src, masked string) {
	src = symbols.Normalize([]byte(raw))
	return src, symbols.Mask(symbols.LangOf(path), src)
}

// annotationRE son las anotaciones y atributos delante de una declaración (`@Ann(x)`, `[Attr("x")]`).
var annotationRE = regexp.MustCompile(`@[\w.]+(?:\([^)]*\))?|^\s*(?:\[[^\]]*\]\s*)+`)

// sigWords son las palabras de una firma antes de su primer paréntesis, sin anotaciones: ahí van los modificadores.
func sigWords(sig string) []string {
	head, _, _ := strings.Cut(annotationRE.ReplaceAllString(sig, " "), "(")
	return strings.Fields(head)
}

// loose son las líneas donde name aparece suelto: no como miembro (`x.name`, `X::name`). A diferencia de bare, un solo `:`
// delante (un tipo anotado, una lista de bases) sí cuenta.
func loose(masked, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		if inSpans(skip, at) || before(masked, at) == '.' {
			return
		}
		if strings.HasSuffix(strings.TrimRight(masked[max(at-8, 0):at], " \t\n"), "::") {
			return
		}
		out = append(out, line(at))
	})
	return out
}

// qualifiedBy son las líneas donde name aparece detrás de `holder` y sep (`Holder.name`, `Holder::name`), fuera de skip.
func qualifiedBy(masked, holder, sep, name string, skip [][2]int) []int {
	line := lineCounter(masked)
	var out []int
	eachWord(masked, name, func(at int) {
		if inSpans(skip, at) {
			return
		}
		head := strings.TrimRight(masked[max(at-200, 0):at], " \t\n")
		head, ok := strings.CutSuffix(head, sep)
		if !ok {
			return
		}
		head = strings.TrimRight(head, " \t\n?!")
		rest, ok := strings.CutSuffix(head, holder)
		if ok && (rest == "" || !isIdent(rest[len(rest)-1])) {
			out = append(out, line(at))
		}
	})
	return out
}
