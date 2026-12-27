// Package codeowners lee un archivo CODEOWNERS con la sintaxis de GitHub y dice quién responde de cada ruta.
//
// Cada línea es `patrón responsable [responsable…]`; `#` abre un comentario; la última línea que coincide gana y una
// línea con patrón y sin responsables deja la ruta sin dueño. Los responsables son `@nombre`, el handle de una persona
// o el nombre de un agente en jig; `@equipo/nombre` se conserva tal cual (jighub no lo resuelve a personas todavía).
// Cualquier otra cosa (un correo, por ejemplo) se descarta y queda anotada en File.Warnings.
//
// Patrones (los de GitHub, que son gitignore con una excepción):
//
//   - todos los archivos
//     *.go         ese nombre en cualquier carpeta
//     /docs/       la carpeta docs de la raíz y todo lo de dentro
//     docs/        cualquier carpeta docs, y todo lo de dentro
//     docs/*       solo los archivos de docs, no los de sus subcarpetas
//     dir/**       todo lo que hay dentro de dir, a cualquier profundidad
//     **/gen/x.go  gen/x.go a cualquier profundidad
//     a/**/b       a/b con cualquier número de carpetas en medio
//
// Un patrón sin `/` salvo al final (`*.go`, `docs/`) puede estar a cualquier profundidad; con `/` al principio o en
// medio, se cuenta desde la raíz. `?` es un carácter que no sea `/`. No hay `[…]` ni `!`.
package codeowners

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Rule es una línea útil del archivo.
type Rule struct {
	Line    int      // número de línea, desde 1
	Pattern string   // tal como se escribió
	Owners  []string // sin la @, en el orden escrito; vacío deja la ruta sin dueño

	re       *regexp.Regexp
	dirOnly  bool // el patrón acababa en `/`: solo cuenta como carpeta
	onlyFile bool // el último tramo es `*`: no alcanza a las subcarpetas (`docs/*`)
}

// File es un CODEOWNERS ya leído.
//
// Con Cut falta una parte y, como gana la última regla que coincide, lo leído puede dar un dueño que no es: quien consulte los
// dueños tiene que mirar Cut antes y no usar ninguno (Suggest ya lo hace; Owners no).
type File struct {
	Rules    []Rule
	Warnings []string // líneas que se descartaron y por qué
	Cut      bool     // no se leyó entero: pasa de un tope o no se pudo leer
	CutLine  int      // línea donde se pasó el primer tope; 0 si no se sabe
	CutWhy   string   // qué pasó, para decirlo en la página

	// Lo mismo que Warnings y CutWhy, para decirlo en el idioma de quien mira (WarningsIn, CutWhyIn). Esos dos van en español.
	said    []func(context.Context) string
	cutSaid func(context.Context) string
}

var es = idioma.Con(context.Background(), "es")

// WarningsIn son los Warnings en el idioma de ctx.
func (f *File) WarningsIn(ctx context.Context) []string {
	var out []string
	for _, say := range f.said {
		out = append(out, say(ctx))
	}
	return out
}

// CutWhyIn es CutWhy en el idioma de ctx.
func (f *File) CutWhyIn(ctx context.Context) string {
	if f.cutSaid == nil {
		return f.CutWhy
	}
	return f.cutSaid(ctx)
}

// cut anota que el archivo no se leyó entero; se queda con la primera causa, haya los avisos que haya.
func (f *File) cut(line int, why func(context.Context) string) {
	if !f.Cut {
		f.Cut, f.CutLine, f.CutWhy, f.cutSaid = true, line, why(es), why
	}
	if line > 0 {
		f.warn(line, why)
	}
}

// Unread es un CODEOWNERS que existe (o puede existir) y no se leyó entero.
func Unread(line int, why string) *File {
	f := &File{}
	f.cut(line, known(why))
	return f
}

// known reconoce los porqués que dan quienes leen el archivo, para poder decirlos en el idioma de quien mira.
func known(why string) func(context.Context) string {
	for _, t := range []idioma.Texto{textos.CodigoEditarNoAnalizar, textos.CodigoEditarIncompleto, textos.CodigoEditarNoLeido, textos.CodigoEditarGrandeInc} {
		if why == t.En(idioma.ES) {
			return t.T
		}
	}
	if n, ok := strings.CutPrefix(why, "pesa más de "); ok { // idioma: no
		if n, ok = strings.CutSuffix(n, " KB"); ok {
			return func(ctx context.Context) string { return textos.CodigoEditarPesaKB.T(ctx, n) }
		}
	}
	return func(context.Context) string { return why }
}

// warn anota una línea descartada, hasta maxWarnings.
func (f *File) warn(line int, msg func(context.Context) string) {
	if len(f.Warnings) < maxWarnings {
		say := func(ctx context.Context) string { return textos.CodigoEditarLinea.T(ctx, line, msg(ctx)) }
		f.Warnings, f.said = append(f.Warnings, say(es)), append(f.said, say)
	}
}

// Topes de un CODEOWNERS ajeno: cada ruta de un cambio se prueba contra cada regla, carpeta a carpeta.
const (
	maxRules    = 500
	maxPattern  = 300 // bytes
	maxStars    = 20  // comodines por patrón
	maxOwners   = 20  // responsables por regla
	maxWarnings = 50

	// Entre todos los patrones: cada byte compilado cuesta unos cientos de bytes de memoria.
	maxPatternBytes = 32 << 10
	// De una sugerencia: rutas que se miran, responsables que salen y tiempo que se gasta.
	maxPaths       = 1000
	maxGroups      = 100
	maxSuggestTime = time.Second
)

// Parse lee el texto de un CODEOWNERS. Nunca falla: lo que no entiende lo anota en Warnings.
func Parse(src string) *File {
	f, err := ajeno.Analizar(context.Background(), "codeowners", len(src), ajeno.Tope, ajeno.Plazo, func() (*File, error) { return parseHere(src), nil })
	if err != nil {
		return Unread(0, textos.CodigoEditarNoAnalizar.En(idioma.ES))
	}
	return f
}

func parseHere(src string) *File {
	f := &File{}
	patternBytes := 0
	for i, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		n := i + 1
		fields := tokens(raw)
		if len(fields) == 0 {
			continue
		}
		if len(f.Rules) >= maxRules {
			f.cut(n, func(ctx context.Context) string { return textos.CodigoEditarMasReglas.T(ctx, maxRules) })
			break
		}
		pat := fields[0]
		if len(pat) > maxPattern || strings.Count(pat, "*")+strings.Count(pat, "?") > maxStars {
			f.cut(n, textos.CodigoEditarPatronGran.T)
			continue
		}
		if patternBytes += len(pat); patternBytes > maxPatternBytes {
			f.cut(n, func(ctx context.Context) string { return textos.CodigoEditarPatronesKB.T(ctx, maxPatternBytes>>10) })
			break
		}
		r := Rule{Line: n, Pattern: pat}
		for _, tok := range fields[1:] {
			if len(tok) > 1 && tok[0] == '@' && strings.Count(tok, "@") == 1 {
				if len(r.Owners) >= maxOwners {
					f.cut(n, func(ctx context.Context) string { return textos.CodigoEditarMasDuenos.T(ctx, maxOwners) })
					break
				}
				r.Owners = append(r.Owners, tok[1:])
				continue
			}
			f.warn(n, func(ctx context.Context) string { return textos.CodigoEditarNoEsDueno.T(ctx, tok) })
		}
		if !r.compile() {
			f.warn(n, func(ctx context.Context) string { return textos.CodigoEditarPatronMalo.T(ctx, pat) })
			continue
		}
		f.Rules = append(f.Rules, r)
	}
	return f
}

// tokens parte una línea en campos separados por espacios, corta el comentario y respeta `\#` y `\ `.
func tokens(line string) []string {
	var out []string
	var cur strings.Builder
	has := false
	flush := func() {
		if has {
			out = append(out, cur.String())
			cur.Reset()
			has = false
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && i+1 < len(line) && (line[i+1] == '#' || line[i+1] == ' '):
			cur.WriteByte(line[i+1])
			has = true
			i++
		case c == '#':
			flush()
			return out
		case c == ' ' || c == '\t':
			flush()
		default:
			cur.WriteByte(c)
			has = true
		}
	}
	flush()
	return out
}

// compile traduce el patrón a una expresión regular sobre rutas con `/`.
func (r *Rule) compile() bool {
	p := r.Pattern
	if p == "" || p == "/" {
		return false
	}
	anchored := strings.HasPrefix(p, "/")
	p = strings.TrimPrefix(p, "/")
	if strings.HasSuffix(p, "/") {
		r.dirOnly = true
		p = strings.TrimRight(p, "/")
	}
	if p == "" {
		return false
	}
	if strings.Contains(p, "/") {
		anchored = true
	}
	segs := strings.Split(p, "/")
	if segs[len(segs)-1] == "*" && len(segs) > 1 {
		r.onlyFile = true
	}
	if len(segs) == 1 && segs[0] == "*" {
		r.onlyFile = true
	}
	var b strings.Builder
	b.WriteString("^")
	if !anchored {
		b.WriteString("(?:.*/)?")
	}
	for i, s := range segs {
		last := i == len(segs)-1
		if s == "**" {
			switch {
			case last:
				// `dir/**`: todo lo de dentro (al menos un tramo más)
				b.WriteString(".+")
			default:
				// `**/` o `/**/`: cero o más carpetas
				b.WriteString("(?:.*/)?")
			}
			continue
		}
		b.WriteString(segRegex(s))
		if !last {
			b.WriteString("/")
		}
	}
	// Alcanzar una carpeta es alcanzar lo de dentro (salvo `docs/*`), y con `/` al final solo cuenta como carpeta. Va en la
	// propia expresión: probar cada carpeta de una ruta muy honda, regla a regla, cuesta el cuadrado de su largo.
	switch {
	case r.onlyFile:
	case r.dirOnly:
		b.WriteString("/(?s:.*)")
	default:
		b.WriteString("(?:/(?s:.*))?")
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	r.re = re
	return true
}

func segRegex(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '*':
			for i+1 < len(s) && s[i+1] == '*' {
				i++
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '\\':
			if i+1 < len(s) {
				i++
				b.WriteString(regexp.QuoteMeta(s[i : i+1]))
			}
		default:
			// Byte a byte: string(c) lo leería como un carácter y rompería «diseño/».
			b.WriteString(regexp.QuoteMeta(s[i : i+1]))
		}
	}
	return b.String()
}

// matches dice si la regla alcanza a la ruta de un archivo.
func (r Rule) matches(path string) bool {
	// `docs/*/` pide una carpeta y no baja a las subcarpetas: no alcanza ningún archivo.
	if r.re == nil || r.onlyFile && r.dirOnly {
		return false
	}
	return r.re.MatchString(path)
}

// Owners devuelve los responsables de una ruta y la línea de la regla que decidió; ok es falso si ninguna regla la
// alcanza o si la última que la alcanza no nombra a nadie.
func (f *File) Owners(path string) (owners []string, line int, ok bool) {
	r, found := f.Match(path)
	return r.Owners, r.Line, found && len(r.Owners) > 0
}

// Match es la regla que decide una ruta: la última que la alcanza, nombre o no a alguien.
func (f *File) Match(path string) (Rule, bool) {
	if f == nil {
		return Rule{}, false
	}
	path = strings.TrimPrefix(path, "/")
	for i := len(f.Rules) - 1; i >= 0; i-- {
		if f.Rules[i].matches(path) {
			return f.Rules[i], true
		}
	}
	return Rule{}, false
}

// Group son las rutas de un cambio que tocan a un mismo responsable.
type Group struct {
	Owner string
	Paths []string
}

// Suggest agrupa por responsable las rutas que toca un cambio, en orden alfabético de responsable. Un archivo con
// varios responsables cuenta para cada uno. Las rutas sin dueño van aparte, en unowned. partial dice que pasaba de los topes y
// no se miraron todas las rutas o no salen todos los responsables. De un archivo que no se leyó entero (Cut) no sale nada: ni
// responsables ni «sin dueño».
func (f *File) Suggest(paths []string) (groups []Group, unowned []string, partial bool) {
	if f != nil && f.Cut {
		return nil, nil, true
	}
	if len(paths) > maxPaths {
		paths, partial = paths[:maxPaths], true
	}
	deadline := time.Now().Add(maxSuggestTime)
	idx := map[string]int{}
	canon := map[string]string{}
	for _, p := range paths {
		if time.Now().After(deadline) {
			partial = true
			break
		}
		owners, _, ok := f.Owners(p)
		if !ok {
			unowned = append(unowned, p)
			continue
		}
		for _, o := range owners {
			key := strings.ToLower(o)
			if _, seen := canon[key]; !seen {
				if len(groups) >= maxGroups {
					partial = true
					continue
				}
				canon[key] = o
				idx[key] = len(groups)
				groups = append(groups, Group{Owner: o})
			}
			g := &groups[idx[key]]
			if len(g.Paths) == 0 || g.Paths[len(g.Paths)-1] != p {
				g.Paths = append(g.Paths, p)
			}
		}
	}
	sort.SliceStable(groups, func(i, j int) bool { return strings.ToLower(groups[i].Owner) < strings.ToLower(groups[j].Owner) })
	return groups, unowned, partial
}
