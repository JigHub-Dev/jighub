package codesearch

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alecthomas/chroma/v2/lexers"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Filters son los filtros de una consulta de texto:
//
//	ruta:src/web  ruta:*.go  ruta:src/**/*.ts   solo rutas que cumplen (sin comodines: «contiene»)
//	-ruta:vendor                                excluye las rutas que cumplen
//	archivo:server.go  archivo:web/a.go         ese archivo: el nombre o el final de la ruta, entero (con comodines, un patrón)
//	-archivo:*_test.go                          excluye esos archivos
//	lenguaje:go  -lenguaje:markdown             por lenguaje (el que detecta chroma por el nombre del archivo)
//	agente:ana  -agente:robot                   quién hizo el último cambio que tocó el archivo
type Filters struct {
	Paths     []string
	NotPaths  []string
	Names     []string
	NotNames  []string
	Langs     []string
	NotLangs  []string
	Agent     string
	NotAgents []string
	// Has y HasNot (contiene: y -contiene:) miran el contenido: el archivo tiene que llevar además esos textos, o ninguno,
	// sin distinguir mayúsculas.
	Has    []string
	HasNot []string
	TooBig bool // había más filtros o comodines de los que se admiten
}

// count es cuántos filtros hay puestos, sin contar agente:.
func (f Filters) count() int {
	return len(f.Paths) + len(f.NotPaths) + len(f.Names) + len(f.NotNames) + len(f.Langs) + len(f.NotLangs) + len(f.NotAgents) + f.ByContent()
}

// ByContent es cuántos filtros miran el contenido.
func (f Filters) ByContent() int { return len(f.Has) + len(f.HasNot) }

// byPath dice si hay algún filtro que se decide con la ruta del archivo.
func (f Filters) byPath() bool { return f.count() > len(f.NotAgents)+f.ByContent() }

// ByAuthor dice si los filtros miran quién tocó el archivo por última vez.
func (f Filters) ByAuthor() bool { return f.Agent != "" || len(f.NotAgents) > 0 }

// AuthorOK dice si un archivo cumple agente: y -agente: según de quién es su último cambio: quien lo entró y, si vino de una
// propuesta, también quien la propuso.
func (f Filters) AuthorOK(agents ...string) bool {
	is := func(name string) bool {
		return slices.ContainsFunc(agents, func(a string) bool { return strings.EqualFold(a, name) })
	}
	if f.Agent != "" && !is(f.Agent) {
		return false
	}
	return !slices.ContainsFunc(f.NotAgents, is)
}

// Topes de los filtros que escribe la gente: cada uno se prueba contra cada ruta del árbol.
const (
	maxFilters    = 10
	maxWildcards  = 8 // por filtro de ruta
	maxFilterTime = 2 * time.Second
	// maxLangName: buscar un nombre que no existe lo compara con los patrones de todos los lenguajes, y cuesta con el cuadrado de
	// su largo (1000 bytes, 400 ms; 200 000, más de un minuto). Ningún lenguaje de chroma se acerca a este largo.
	maxLangName = 40
)

// ErrSlowFilter dice que filtrar las rutas del árbol pasó del plazo.
var ErrSlowFilter = idioma.NuevoError(textos.CodigoBuscaSlowFilter)

// Any dice si hay algún filtro puesto.
func (f Filters) Any() bool { return f.count() > 0 || f.Agent != "" }

// ParseQuery separa los filtros del patrón. El patrón conserva los espacios tal como se escribieron entre sus palabras.
func ParseQuery(raw string) (string, Filters) {
	var f Filters
	var keep strings.Builder
	rest := raw
	for {
		trimmed := strings.TrimLeft(rest, " \t")
		gap := rest[:len(rest)-len(trimmed)]
		if trimmed == "" {
			break
		}
		tok, after := nextToken(trimmed)
		rest = after
		if key, val, ok := filterToken(tok); ok {
			literal := key == "contiene" || key == "-contiene" // * y ? son texto
			if key != "agente" && (f.count() >= maxFilters || !literal && strings.Count(val, "*")+strings.Count(val, "?") > maxWildcards) {
				f.TooBig = true
				continue
			}
			switch key {
			case "ruta":
				f.Paths = append(f.Paths, val)
			case "-ruta":
				f.NotPaths = append(f.NotPaths, val)
			case "archivo":
				f.Names = append(f.Names, val)
			case "-archivo":
				f.NotNames = append(f.NotNames, val)
			case "lenguaje":
				f.Langs = appendFold(f.Langs, val)
			case "-lenguaje":
				f.NotLangs = appendFold(f.NotLangs, val)
			case "-agente":
				f.NotAgents = appendFold(f.NotAgents, val)
			case "agente":
				f.Agent = val
			case "contiene":
				f.Has = appendFold(f.Has, val)
			case "-contiene":
				f.HasNot = appendFold(f.HasNot, val)
			}
			continue
		}
		if keep.Len() > 0 {
			keep.WriteString(gap)
		}
		keep.WriteString(tok)
	}
	return keep.String(), f
}

// appendFold añade v si no está ya, sin distinguir mayúsculas.
func appendFold(list []string, v string) []string {
	if slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, v) }) {
		return list
	}
	return append(list, v)
}

// nextToken toma el primer token (hasta un espacio fuera de comillas) y devuelve lo que sigue.
func nextToken(s string) (tok, rest string) {
	inQ := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			inQ = !inQ
		case (c == ' ' || c == '\t') && !inQ:
			return s[:i], s[i:]
		}
	}
	return s, ""
}

var filterKeys = map[string]string{
	"ruta": "ruta", "path": "ruta", "-ruta": "-ruta", "-path": "-ruta",
	"archivo": "archivo", "filename": "archivo", "-archivo": "-archivo", "-filename": "-archivo",
	"lenguaje": "lenguaje", "lang": "lenguaje", "language": "lenguaje",
	"-lenguaje": "-lenguaje", "-lang": "-lenguaje", "-language": "-lenguaje",
	"agente": "agente", "agent": "agente", "-agente": "-agente", "-agent": "-agente",
	// Sin alias en inglés: «content:» es texto corriente en CSS.
	"contiene": "contiene", "-contiene": "-contiene",
}

func filterToken(tok string) (key, val string, ok bool) {
	k, v, found := strings.Cut(tok, ":")
	if !found {
		return "", "", false
	}
	key, known := filterKeys[strings.ToLower(k)]
	v = strings.Trim(v, `"`)
	if !known || v == "" {
		return "", "", false
	}
	return key, v, true
}

// Unquote quita las comillas dobles que delimitan una frase («"func main"»). Para buscar las comillas mismas se ponen dos veces.
func Unquote(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		return p[1 : len(p)-1]
	}
	return p
}

// PathFilter prepara los filtros de ruta y de lenguaje y devuelve quien dice si una ruta los cumple.
func (f Filters) PathFilter() func(string) bool {
	langs, _ := resolveLangs(f.Langs)
	notLangs, _ := resolveLangs(f.NotLangs)
	return f.pathFilter(langs, notLangs)
}

// pathFilter es PathFilter con los lenguajes ya resueltos: por cada ruta solo se compara.
func (f Filters) pathFilter(langs, notLangs []string) func(string) bool {
	globs := func(patterns []string, of func(string) func(string) bool) []func(string) bool {
		out := make([]func(string) bool, len(patterns))
		for i, p := range patterns {
			out[i] = of(p)
		}
		return out
	}
	paths, notPaths := globs(f.Paths, glob), globs(f.NotPaths, glob)
	names, notNames := globs(f.Names, nameGlob), globs(f.NotNames, nameGlob)
	return func(p string) bool {
		lp := strings.ToLower(p)
		for _, match := range paths {
			if !match(lp) {
				return false
			}
		}
		for _, match := range notPaths {
			if match(lp) {
				return false
			}
		}
		for _, match := range names {
			if !match(lp) {
				return false
			}
		}
		for _, match := range notNames {
			if match(lp) {
				return false
			}
		}
		if len(f.Langs) == 0 && len(notLangs) == 0 {
			return true
		}
		lang := Language(p)
		if lang != "" && slices.Contains(notLangs, lang) {
			return false
		}
		return len(f.Langs) == 0 || lang != "" && slices.Contains(langs, lang)
	}
}

// nameGlob prepara un patrón de `archivo:`: sin comodines, el nombre o el final de la ruta enteros; con ellos, como `ruta:`.
func nameGlob(pattern string) func(lp string) bool {
	lpat := strings.ToLower(pattern)
	if strings.ContainsAny(lpat, "*?") {
		return glob(lpat)
	}
	return func(lp string) bool { return lp == lpat || strings.HasSuffix(lp, "/"+lpat) }
}

// glob prepara un patrón de `ruta:` para rutas en minúsculas. Sin comodines es «contiene» (sin distinguir mayúsculas). Con * ? o
// ** se compara con la ruta entera y, si el patrón no lleva barras, también con el nombre: `*` no cruza carpetas, `**` sí.
func glob(pattern string) func(lp string) bool {
	lpat := strings.ToLower(pattern)
	if !strings.ContainsAny(lpat, "*?") {
		return func(lp string) bool { return strings.Contains(lp, lpat) }
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(lpat); i++ {
		switch c := lpat[i]; c {
		case '*':
			if i+1 < len(lpat) && lpat[i+1] == '*' {
				b.WriteString(".*")
				i++
				if i+1 < len(lpat) && lpat[i+1] == '/' { // «**/x» también casa con «x» en la raíz
					b.WriteString("/?")
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			// Byte a byte: string(c) lo leería como un carácter y rompería «diseño/».
			b.WriteString(regexp.QuoteMeta(lpat[i : i+1]))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return func(string) bool { return false }
	}
	return func(lp string) bool {
		return re.MatchString(lp) || (!strings.Contains(lpat, "/") && re.MatchString(path.Base(lp)))
	}
}

// Select aparta los archivos que cumplen los filtros de ruta y de lenguaje; sin filtro de ruta deja fuera el ruido y dice cuántos.
// Con filtros pide el hueco de búsqueda antes de preparar nada, gasta del tiempo de quien lo pide y del plazo de su búsqueda (como
// mucho maxFilterTime) y respeta ctx. Un lenguaje que no conoce es *UnknownLangError.
func Select(ctx context.Context, f Filters, all []File) (files []File, noise int, err error) {
	filtered := f.byPath()
	if filtered {
		done, err := turn(ctx)
		if err != nil {
			return nil, 0, err
		}
		defer done()
	}
	deadline := time.Now().Add(min(maxFilterTime, timeLeft(ctx)))
	pass := func(string) bool { return true }
	if filtered {
		langs, unknown := resolveLangs(f.Langs)
		notLangs, unknownNot := resolveLangs(f.NotLangs)
		if unknown = append(unknown, unknownNot...); len(unknown) > 0 {
			return nil, 0, &UnknownLangError{Langs: unknown}
		}
		pass = f.pathFilter(langs, notLangs)
	}
	// Sin nada fuera se devuelve all, sin copiarla (con 190 000 archivos son megas). La copia crece con lo que queda: un filtro
	// que deja pocos no retiene el sitio de todos.
	copied := false
	drop := func(i int) {
		if !copied {
			copied, files = true, append([]File(nil), all[:i]...)
		}
	}
	for i, file := range all {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if time.Now().After(deadline) {
				return nil, 0, ErrSlowFilter
			}
		}
		if !pass(file.Path) {
			drop(i)
			continue
		}
		if len(f.Paths) == 0 && len(f.Names) == 0 && IsNoise(file.Path) {
			noise++
			drop(i)
			continue
		}
		if copied {
			files = append(files, file)
		}
	}
	if !copied {
		files = all[:len(all):len(all)]
	}
	return files, noise, nil
}

var (
	langCache  sync.Map // extensión o nombre -> nombre del lenguaje en minúsculas ("" si no hay)
	nLangCache atomic.Int32
)

// Las claves salen de los nombres de archivo de los proyectos: se recuerdan como mucho maxLangCache y de maxLangKey bytes. Al
// llegar al tope se vacía: lo que se usa vuelve a entrar y unas extensiones inventadas no dejan sin memoria a las demás.
const (
	maxLangCache = 4096
	maxLangKey   = 255
)

// Language es el lenguaje de un archivo según su nombre, en minúsculas ("" si chroma no lo conoce).
func Language(p string) string {
	base := path.Base(p)
	key := strings.ToLower(path.Ext(base))
	if key == "" {
		key = "=" + strings.ToLower(base)
	}
	if v, ok := langCache.Load(key); ok {
		return v.(string)
	}
	name := ""
	if lx := lexers.Match(base); lx != nil {
		name = strings.ToLower(lx.Config().Name)
	}
	if len(key) <= maxLangKey {
		if nLangCache.Load() >= maxLangCache {
			langCache.Clear()
			nLangCache.Store(0)
		}
		// Clone: key puede ser un trozo de p y retendría la ruta entera.
		if _, ya := langCache.LoadOrStore(strings.Clone(key), name); !ya {
			nLangCache.Add(1)
		}
	}
	return name
}

// findLexer busca un lenguaje por nombre, alias o extensión (las pruebas cuentan cuántas veces).
var findLexer = lexers.Get

// canonLang lleva lo que escribió el usuario (go, golang, js, ts…) al nombre que chroma da a ese lenguaje; "" si no lo conoce.
func canonLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) > maxLangName {
		return ""
	}
	if lx := findLexer(s); lx != nil {
		return strings.ToLower(lx.Config().Name)
	}
	return ""
}

// UnknownLangError dice qué lenguajes del filtro no conoce chroma.
type UnknownLangError struct{ Langs []string }

func (e *UnknownLangError) Error() string {
	return "lenguaje desconocido: " + strings.Join(e.Langs, ", ")
}

// resolveLangs busca una vez cada lenguaje del filtro: known son sus nombres en chroma, sin repetidos.
func resolveLangs(asked []string) (known, unknown []string) {
	for _, l := range asked {
		switch name := canonLang(l); {
		case name == "":
			unknown = append(unknown, l)
		case !slices.Contains(known, name):
			known = append(known, name)
		}
	}
	return known, unknown
}

// IsNoise dice si un archivo es de los que casi nunca se buscan a propósito: código generado, compilado o de dependencias.
// Con un filtro `ruta:` explícito se muestran igual.
func IsNoise(p string) bool {
	l := strings.ToLower(p)
	for _, suf := range []string{"_templ.go", ".sql.go", ".min.js", ".min.css", ".map", "package-lock.json", "go.sum", "cargo.lock"} {
		if strings.HasSuffix(l, suf) {
			return true
		}
	}
	if strings.Contains(l, "/fixtures/") {
		return true
	}
	// Carpetas de salida y de dependencias, en la raíz o dentro de otra.
	for _, dir := range []string{"dist/", "node_modules/", "vendor/"} {
		if strings.HasPrefix(l, dir) || strings.Contains(l, "/"+dir) {
			return true
		}
	}
	return false
}
