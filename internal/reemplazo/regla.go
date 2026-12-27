// Package reemplazo busca y reemplaza texto en un proyecto: la vista previa y lo que se aplica salen del mismo cálculo sobre un @N
// fijo (docs/diseno/CAMBIOS-EN-LOTE.md). Aquí se calcula; escribir es internal/escritura, con las reglas de cualquier envío.
package reemplazo

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/rutaglob"
	"jighub/internal/textos"
)

// Topes de lo que se pide.
const (
	MaxFind  = codesearch.MaxPattern // bytes de lo que se busca
	MaxWith  = 4000                  // bytes de por qué se cambia
	MaxGlobs = 20                    // patrones de ruta en paths y en exclude
	maxGlob  = 200                   // bytes de un patrón de ruta
	maxParts = 32                    // tramos de un patrón de ruta
	maxMotif = 200                   // caracteres del motivo, como escritura.MaxMotive

	// maxPerFile es cuántas coincidencias se atienden en un archivo (las descartadas por «palabra entera» también cuentan).
	maxPerFile = 20_000
)

// Options es lo que se quiere buscar y por qué cambiarlo.
type Options struct {
	Find, With string
	// Mode dice cómo se lee Find: ModeLiteral, ModeWildcard o ModeRegex.
	Mode       string
	IgnoreCase bool
	Word       bool // solo como palabra entera
	// Paths deja solo los archivos que casen con alguno (vacío: todos) y Exclude quita los que casen. `*` y `?` dentro de un
	// tramo, `**` cualquier número de carpetas; sin «/», se compara el nombre del archivo.
	Paths, Exclude []string
	// Files, si no está vacío, limita a esas rutas exactas: las que se eligieron en la vista previa.
	Files []string
}

// Cómo se lee lo que se busca.
const (
	ModeLiteral  = ""         // tal cual
	ModeWildcard = "wildcard" // «*» es cualquier texto de la misma línea, lo más corto posible
	ModeRegex    = "regex"    // expresión regular RE2, solo donde la instalación las tiene encendidas
)

// Los topes de un patrón: con ellos no puede explotar. El motor (RE2) no retrocede, así que lo que hay que acotar es lo que mira y
// lo que escribe.
const (
	maxStars       = 8        // «*» en un patrón con comodines
	maxRefs        = 20       // «$1»…«$9» en el texto nuevo
	maxPatternLine = 16 << 10 // bytes de una línea con coincidencias de un patrón
	maxRegexOnLine = 1000     // coincidencias de una expresión regular en una línea: cada una puede mirar la línea entera
)

// Invalid es por qué no se puede buscar eso.
type Invalid struct {
	Field, Msg string
	dice       func(context.Context) string
}

func (e *Invalid) Error() string { return e.Msg }

// Mensaje es Msg en el idioma de ctx.
func (e *Invalid) Mensaje(ctx context.Context) string {
	if e.dice == nil {
		return e.Msg
	}
	return e.dice(ctx)
}

func invalid(field string, dice func(context.Context) string) error {
	return &Invalid{Field: field, Msg: dice(textos.ProyectoBaseBEnEspanol), dice: dice}
}

// con es un texto con un dato que ya se sabe.
func con[A any](t idioma.Con1[A], a A) func(context.Context) string {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

// Rule es una petición ya comprobada.
type Rule struct {
	o              Options
	re             *regexp.Regexp      // el patrón, o el texto sin distinguir mayúsculas; nil: texto tal cual
	tmpl           []piece             // el texto nuevo de un patrón, en trozos; nil con texto
	need           *codesearch.Matcher // para preseleccionar con el índice; nil: hay que leer todo
	paths, exclude [][]string
	only           map[string]bool
}

// Compile comprueba lo que se pide.
func Compile(ctx context.Context, o Options) (*Rule, error) {
	switch {
	case o.Find == "":
		return nil, invalid("find", textos.ProyectoBaseBFaltaBuscar.T)
	case len(o.Find) > MaxFind:
		return nil, invalid("find", con(textos.ProyectoBaseBBuscarLargo, MaxFind))
	case strings.ContainsAny(o.Find, "\r\n"):
		return nil, invalid("find", textos.ProyectoBaseBBuscarUnaLinea.T)
	case !utf8.ValidString(o.Find) || strings.ContainsRune(o.Find, 0):
		return nil, invalid("find", textos.ProyectoBaseBBuscarNoTexto.T)
	case len(o.With) > MaxWith:
		return nil, invalid("with", con(textos.ProyectoBaseBNuevoLargo, MaxWith))
	case !utf8.ValidString(o.With) || strings.ContainsRune(o.With, 0):
		return nil, invalid("with", textos.ProyectoBaseBNuevoNoTexto.T)
	case len(o.Files) > escritura.MaxFiles:
		return nil, invalid("files", con(textos.ProyectoBaseBMaxArchivos, escritura.MaxFiles))
	case o.Mode != ModeLiteral && o.Mode != ModeWildcard && o.Mode != ModeRegex:
		return nil, invalid("mode", textos.ProyectoBaseBModo.T)
	case o.Mode == ModeLiteral && o.Find == o.With && !o.IgnoreCase:
		return nil, invalid("with", textos.ProyectoBaseBMismoTexto.T)
	}
	r := &Rule{o: o}
	var err error
	if r.paths, err = globs("paths", o.Paths); err != nil {
		return nil, err
	}
	if r.exclude, err = globs("exclude", o.Exclude); err != nil {
		return nil, err
	}
	if len(o.Files) > 0 {
		r.only = make(map[string]bool, len(o.Files))
		for _, f := range o.Files {
			r.only[f] = true
		}
	}
	if o.Mode != ModeLiteral {
		if err := r.pattern(ctx); err != nil {
			return nil, err
		}
		return r, nil
	}
	if o.IgnoreCase {
		if r.re, err = regexp.Compile("(?i)" + regexp.QuoteMeta(o.Find)); err != nil {
			return nil, invalid("find", textos.ProyectoBaseBNoBuscaTexto.T)
		}
	}
	if strings.TrimSpace(o.Find) != "" { // solo espacios no preselecciona nada
		if r.need, err = codesearch.Compile(codesearch.Options{Pattern: o.Find, CaseSensitive: !o.IgnoreCase}); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// pattern compila un patrón con comodines o una expresión regular y trocea el texto nuevo.
func (r *Rule) pattern(ctx context.Context) error {
	o := r.o
	var err error
	groups := 0
	switch o.Mode {
	case ModeRegex:
		// CompileFor mira el interruptor de la instalación, el coste del patrón y lo apunta al cupo de quien pide.
		m, failed := codesearch.CompileFor(ctx, codesearch.Options{Pattern: o.Find, Regex: true, CaseSensitive: !o.IgnoreCase})
		var bad *codesearch.SyntaxError
		switch {
		case errors.As(failed, &bad):
			return invalid("find", func(ctx context.Context) string {
				reason, hint := bad.Explica(ctx)
				return strings.TrimSpace(reason + " " + hint)
			})
		case errors.Is(failed, codesearch.ErrEmpty):
			return invalid("find", textos.ProyectoBaseBFaltaExpresion.T)
		case failed != nil:
			return failed
		}
		r.re, r.need, groups = m.Re, m, m.Re.NumSubexp()
	default:
		parts := strings.Split(o.Find, "*")
		groups = len(parts) - 1
		longest := ""
		for i, p := range parts {
			// Con texto fijo en los dos extremos se sabe dónde empieza y dónde acaba cada coincidencia.
			if p == "" {
				if i == 0 || i == len(parts)-1 {
					return invalid("find", textos.ProyectoBaseBExtremos.T)
				}
				return invalid("find", textos.ProyectoBaseBDosAsteriscos.T)
			}
			if len(strings.TrimSpace(p)) > len(strings.TrimSpace(longest)) {
				longest = p
			}
			parts[i] = regexp.QuoteMeta(p)
		}
		if groups > maxStars {
			return invalid("find", con(textos.ProyectoBaseBMaxAsteriscos, maxStars))
		}
		if strings.TrimSpace(longest) == "" {
			return invalid("find", textos.ProyectoBaseBSoloEspacios.T)
		}
		expr := strings.Join(parts, "(.*?)")
		if o.IgnoreCase {
			expr = "(?i)" + expr
		}
		// El «(?:)» delante apaga el onepass de regexp, como en codesearch.Compile.
		if r.re, err = regexp.Compile("(?:)" + expr); err != nil {
			return invalid("find", textos.ProyectoBaseBNoBuscaPatron.T)
		}
		if r.need, err = codesearch.Compile(codesearch.Options{Pattern: longest, CaseSensitive: !o.IgnoreCase}); err != nil {
			return err
		}
	}
	r.tmpl, err = template(o.With, groups)
	return err
}

// piece es un trozo del texto nuevo: texto, o lo que casó el grupo group (1 a 9).
type piece struct {
	text  string
	group int
}

// template lee el texto nuevo de un patrón: «$1» a «$9» son lo que casó cada «*» o grupo, «$$» es «$» y cualquier otro «$» se
// queda como está (el código está lleno de ellos).
func template(with string, groups int) ([]piece, error) {
	out := []piece{}
	var text strings.Builder
	refs := 0
	for i := 0; i < len(with); i++ {
		c := with[i]
		if c != '$' || i+1 == len(with) {
			text.WriteByte(c)
			continue
		}
		switch next := with[i+1]; {
		case next == '$':
			text.WriteByte('$')
			i++
		case next >= '1' && next <= '9':
			n := int(next - '0')
			if n > groups {
				return nil, invalid("with", func(ctx context.Context) string { return textos.ProyectoBaseBNoExisteGrupo.T(ctx, n, groups) })
			}
			if refs++; refs > maxRefs {
				return nil, invalid("with", con(textos.ProyectoBaseBMaxReferencias, maxRefs))
			}
			out = append(out, piece{text: text.String()}, piece{group: n})
			text.Reset()
			i++
		default:
			text.WriteByte(c)
		}
	}
	return append(out, piece{text: text.String()}), nil
}

// expand arma lo que va en el lugar de una coincidencia, sin pasar de max bytes.
func expand(tmpl []piece, line string, loc []int, max int64) (string, bool) {
	var b strings.Builder
	for _, p := range tmpl {
		s := p.text
		if p.group > 0 {
			s = ""
			if from := loc[2*p.group]; from >= 0 { // un grupo que no participó queda vacío
				s = line[from:loc[2*p.group+1]]
			}
		}
		if int64(b.Len())+int64(len(s)) > max {
			return "", false
		}
		b.WriteString(s)
	}
	return b.String(), true
}

// patternSpans son las coincidencias de un patrón en una línea entera (con «^» y «$» de la línea). max acota lo que suman sus
// reemplazos.
func (r *Rule) patternSpans(line string, budget *int, max int64) ([]span, error) {
	if len(line) > maxPatternLine {
		if r.re.MatchString(line) {
			return nil, errLongLine
		}
		return nil, nil
	}
	var out []span
	most := *budget + 1
	if r.o.Mode == ModeRegex {
		most = min(most, maxRegexOnLine+1)
	}
	found := r.re.FindAllStringSubmatchIndex(line, most)
	if r.o.Mode == ModeRegex && len(found) > maxRegexOnLine {
		return nil, errTooMany
	}
	for _, loc := range found {
		if *budget--; *budget < 0 {
			return nil, errTooMany
		}
		from, to := loc[0], loc[1]
		if to == from || r.o.Word && !wholeWord(line, from, to) {
			continue
		}
		with, ok := expand(r.tmpl, line, loc, max)
		if !ok {
			return nil, errTooBig
		}
		max -= int64(len(with))
		out = append(out, span{from, to, with})
	}
	return out, nil
}

func globs(field string, in []string) ([][]string, error) {
	var out [][]string
	for _, g := range in {
		g = strings.TrimPrefix(strings.TrimSpace(g), "/")
		if g == "" {
			continue
		}
		if len(out) == MaxGlobs {
			return nil, invalid(field, con(textos.ProyectoBaseBMaxGlobs, MaxGlobs))
		}
		if strings.HasSuffix(g, "/") {
			g += "**"
		}
		parts := strings.Split(g, "/")
		if len(g) > maxGlob || len(parts) > maxParts {
			return nil, invalid(field, func(ctx context.Context) string { return textos.ProyectoBaseBGlobLargo.T(ctx, maxGlob, maxParts) })
		}
		if len(parts) == 1 { // «*.go» es en cualquier carpeta
			parts = []string{"**", g}
		}
		out = append(out, parts)
	}
	return out, nil
}

// Selects dice si el archivo entra en lo pedido.
func (r *Rule) Selects(path string) bool {
	if r.only != nil && !r.only[path] {
		return false
	}
	parts := strings.Split(path, "/")
	matches := func(list [][]string) bool {
		for _, g := range list {
			if rutaglob.Match(g, parts) {
				return true
			}
		}
		return false
	}
	return (len(r.paths) == 0 || matches(r.paths)) && !matches(r.exclude)
}

// span es un trozo de una línea y lo que va en su lugar.
type span struct {
	from, to int
	with     string
}

var errTooMany = errors.New("demasiadas coincidencias en un archivo") // idioma: no: interno; plan.go pone su texto

var errTooBig = errors.New("el archivo quedaría demasiado grande") // idioma: no: interno; plan.go pone su texto

var errLongLine = errors.New("una línea demasiado larga para un patrón") // idioma: no: interno; plan.go pone su texto

// spans son las coincidencias de una línea, sin solaparse, de izquierda a derecha. budget es cuántas quedan por atender.
func (r *Rule) spans(line string, budget *int) ([]span, error) {
	var out []span
	for pos := 0; pos < len(line); {
		var from, to int
		if r.re != nil {
			loc := r.re.FindStringIndex(line[pos:]) // sin anclas: recortar la línea no cambia lo que casa
			if loc == nil {
				break
			}
			from, to = pos+loc[0], pos+loc[1]
		} else {
			i := strings.Index(line[pos:], r.o.Find)
			if i < 0 {
				break
			}
			from, to = pos+i, pos+i+len(r.o.Find)
		}
		if *budget--; *budget < 0 {
			return nil, errTooMany
		}
		if to == from || r.o.Word && !wholeWord(line, from, to) {
			_, n := utf8.DecodeRuneInString(line[from:])
			pos = from + max(n, 1)
			continue
		}
		out = append(out, span{from, to, r.o.With})
		pos = to
	}
	return out, nil
}

func wordRune(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }

// wholeWord dice si line[from:to] no parte una palabra por ninguno de sus dos extremos.
func wholeWord(line string, from, to int) bool {
	first, _ := utf8.DecodeRuneInString(line[from:to])
	last, _ := utf8.DecodeLastRuneInString(line[from:to])
	before, _ := utf8.DecodeLastRuneInString(line[:from])
	after, _ := utf8.DecodeRuneInString(line[to:])
	return !(from > 0 && wordRune(before) && wordRune(first)) && !(to < len(line) && wordRune(after) && wordRune(last))
}

// Apply reemplaza línea por línea, conservando los finales de línea de cada una. n cuenta los reemplazos que cambian algo; el
// resultado no pasa de max bytes. Con ctx vencido para entre líneas y devuelve su error.
func (r *Rule) Apply(ctx context.Context, content string, max int64) (out string, n int, err error) {
	crlf := strings.Contains(content, "\r\n")
	var b strings.Builder
	last, budget := 0, maxPerFile
	for at := 0; at < len(content); {
		end, next := len(content), len(content)
		if nl := strings.IndexByte(content[at:], '\n'); nl >= 0 {
			end, next = at+nl, at+nl+1
		}
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		line := strings.TrimSuffix(content[at:end], "\r")
		var found []span
		if r.tmpl != nil {
			found, err = r.patternSpans(line, &budget, max)
		} else {
			found, err = r.spans(line, &budget)
		}
		if err != nil {
			return "", 0, err
		}
		for _, s := range found {
			with := s.with
			if crlf { // las líneas nuevas, con el final de las del archivo
				with = strings.ReplaceAll(strings.ReplaceAll(with, "\r\n", "\n"), "\n", "\r\n")
			}
			if with == line[s.from:s.to] {
				continue
			}
			b.WriteString(content[last : at+s.from])
			b.WriteString(with)
			last = at + s.to
			n++
			if int64(b.Len()) > max {
				return "", 0, errTooBig
			}
		}
		at = next
	}
	if n == 0 {
		return content, 0, nil
	}
	b.WriteString(content[last:])
	if int64(b.Len()) > max {
		return "", 0, errTooBig
	}
	return b.String(), n, nil
}

// Motive es el motivo cuando quien reemplaza no dice otro: una línea que cabe siempre.
func (o Options) Motive() string { return o.MotiveEn(textos.ProyectoBaseBEnEspanol) }

// MotiveEn es Motive en el idioma de ctx, para proponerlo en el formulario.
func (o Options) MotiveEn(ctx context.Context) string {
	short := func(s string) string {
		s = strings.Join(strings.Fields(s), " ")
		if c := []rune(s); len(c) > 60 {
			return string(c[:59]) + "…"
		}
		return s
	}
	m := textos.ProyectoBaseBReemplazarPor.T(ctx, short(o.Find), short(o.With))
	if o.With == "" {
		m = textos.ProyectoBaseBQuitar.T(ctx, short(o.Find))
	}
	if c := []rune(m); len(c) > maxMotif {
		m = string(c[:maxMotif])
	}
	return m
}
