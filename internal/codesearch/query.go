// Package codesearch busca texto exacto y expresiones regulares en el árbol de un @N.
//
// El índice es por contenido: la clave es el hash del archivo que da `tree` de jig, de modo que un archivo que no cambió entre
// dos @N se guarda una sola vez. PostgreSQL (pg_trgm) solo preselecciona los archivos que pueden coincidir, con literales
// que toda coincidencia tiene que contener; quien decide qué líneas coinciden es siempre el motor RE2 de Go, así que SQL y
// Go no pueden discrepar.
package codesearch

import (
	"context"
	"errors"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"sync/atomic"
)

// Options es lo que el usuario pidió buscar.
type Options struct {
	Pattern       string
	Regex         bool // el patrón es una expresión regular RE2; si no, es un texto literal
	CaseSensitive bool
	Word          bool // solo palabras completas
}

// Matcher es una búsqueda ya compilada.
type Matcher struct {
	Re   *regexp.Regexp
	Need *Need // lo que todo archivo con coincidencias contiene; nil si no se pudo deducir nada
	// Literal es el texto buscado tal cual cuando no es regex; sirve para resaltar sin pasar por el motor.
	Literal string
	cost    int // instrucciones del programa: lo que cuesta cada byte que mira el motor
}

// ErrEmpty es la consulta sin patrón.
var ErrEmpty = errors.New("escribe qué buscar")

// SyntaxError es un patrón inválido, con una explicación en español y, si ayuda, una sugerencia.
type SyntaxError struct {
	Pattern string
	Reason  string
	Hint    string
}

func (e *SyntaxError) Error() string { return e.Reason }

// MaxPattern es el largo máximo del patrón en bytes.
const MaxPattern = 500

// maxProgram es el tope de instrucciones de una expresión regular compilada.
const maxProgram = 500

// regexOff apaga las expresiones regulares que escribe una persona (config.Regex) hasta medirlas en la instalación.
var regexOff atomic.Bool

// SetRegexOff se llama al arrancar. Vale para todo lo que entra por CompileFor: búsqueda de un proyecto, entre proyectos y en la
// historia, por la web, la API o MCP.
func SetRegexOff(off bool) { regexOff.Store(off) }

// RegexOn dice si se admiten expresiones regulares.
func RegexOn() bool { return !regexOff.Load() }

// CompileFor es Compile para quien pide: solo con hueco de búsqueda (el de Enter, si lo hay) y apuntándole lo que tarda, también
// cuando el patrón se rechaza. Sin hueco o sin cuota no se llega a mirar el patrón.
func CompileFor(ctx context.Context, o Options) (*Matcher, error) {
	if o.Regex && regexOff.Load() {
		return nil, &SyntaxError{Pattern: o.Pattern, Reason: "Las expresiones regulares están apagadas en esta instalación.", Hint: "Busca como texto."}
	}
	done, err := turn(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return Compile(o)
}

// Compile arma el motor de una búsqueda. Un patrón inválido o demasiado caro devuelve *SyntaxError. Lo que escribe otra persona
// entra por CompileFor.
func Compile(o Options) (*Matcher, error) {
	p := o.Pattern
	if strings.TrimSpace(p) == "" {
		return nil, ErrEmpty
	}
	if len(p) > MaxPattern {
		return nil, &SyntaxError{Pattern: p, Reason: "El patrón es demasiado largo (máximo " + strconv.Itoa(MaxPattern) + " caracteres)."}
	}
	expr := p
	if !o.Regex {
		expr = regexp.QuoteMeta(p)
	}
	if o.Word {
		expr = `\b(?:` + expr + `)\b`
	}
	if !o.CaseSensitive {
		expr = `(?i)` + expr
	}
	// Primero lo que cuesta analizar, luego el tamaño sobre el árbol, y solo entonces se compila, una vez.
	tooBig := &SyntaxError{Pattern: p, Reason: "La expresión es demasiado grande.", Hint: "Usa menos repeticiones como {100}, menos alternativas o menos clases Unicode."}
	if o.Regex && parseTooCostly(expr) {
		return nil, tooBig
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, explain(p, err)
	}
	// El motor es lineal en el texto y en el tamaño del programa: `(a{100}){10}` multiplica por mil cada byte del árbol.
	m := &Matcher{cost: programSize(tree)}
	if o.Regex && m.cost > maxProgram {
		return nil, tooBig
	}
	// El «(?:)» delante apaga el onepass de regexp, cuya memoria crece con el cuadrado del patrón anclado (`^a?b?c?…[\p{Lo}]$`, de
	// menos de 500 bytes, asignaba 840 MB). No cambia qué coincide ni los grupos; el tamaño se mide sobre expr.
	if m.Re, err = regexp.Compile("(?:)" + expr); err != nil {
		return nil, explain(p, err)
	}
	if !o.Regex {
		m.Literal = p
	}
	m.Need = needOf(tree.Simplify())
	return m, nil
}

// explain traduce el error del motor de expresiones regulares.
func explain(pattern string, err error) *SyntaxError {
	out := &SyntaxError{Pattern: pattern, Reason: "La expresión regular no es válida."}
	var se *syntax.Error
	if !errors.As(err, &se) {
		out.Reason = "La expresión regular no es válida: " + err.Error()
		return out
	}
	frag := se.Expr
	switch se.Code {
	case syntax.ErrMissingParen:
		out.Reason = "Falta cerrar un paréntesis."
		out.Hint = "Para buscar un paréntesis literal escríbelo como \\( o \\)."
	case syntax.ErrUnexpectedParen:
		out.Reason = "Hay un paréntesis de cierre que no abre nada."
		out.Hint = "Para buscar un paréntesis literal escríbelo como \\( o \\)."
	case syntax.ErrMissingBracket:
		out.Reason = "Falta cerrar un corchete."
		out.Hint = "Para buscar un corchete literal escríbelo como \\[ o \\]."
	case syntax.ErrMissingRepeatArgument:
		out.Reason = "«" + frag + "» no tiene nada que repetir."
		out.Hint = "Los operadores *, + y ? repiten lo anterior. Para buscarlos tal cual, escríbelos como \\*, \\+ o \\?."
	case syntax.ErrInvalidRepeatOp:
		out.Reason = "Operador de repetición mal puesto: «" + frag + "»."
	case syntax.ErrInvalidRepeatSize:
		out.Reason = "El número de repeticiones «" + frag + "» es demasiado grande (el máximo es 1000)."
	case syntax.ErrInvalidEscape:
		out.Reason = "Secuencia con barra invertida no válida: «" + frag + "»."
		if strings.HasPrefix(frag, `\`) && len(frag) == 2 && frag[1] >= '1' && frag[1] <= '9' {
			out.Reason = "RE2 no admite referencias hacia atrás como «" + frag + "»."
			out.Hint = "Prueba con una búsqueda más simple; la sintaxis RE2 evita las expresiones que se vuelven lentas."
		}
	case syntax.ErrTrailingBackslash:
		out.Reason = "El patrón termina en una barra invertida sin nada después."
		out.Hint = "Para buscar una barra invertida escríbela como \\\\."
	case syntax.ErrInvalidCharRange:
		out.Reason = "Rango de caracteres no válido: «" + frag + "»."
	case syntax.ErrInvalidCharClass:
		out.Reason = "Clase de caracteres no válida: «" + frag + "»."
	case syntax.ErrInvalidPerlOp:
		out.Reason = "Esa construcción no existe en RE2: «" + frag + "»."
		out.Hint = "RE2 no tiene anticipación ni retroceso de lectura (?=, ?!, ?<=, ?<!). Sí admite (?i), (?:...) y (?P<nombre>...)."
	case syntax.ErrInvalidNamedCapture:
		out.Reason = "Nombre de grupo no válido: «" + frag + "»."
	case syntax.ErrNestingDepth:
		out.Reason = "Demasiados paréntesis anidados."
	case syntax.ErrLarge:
		out.Reason = "La expresión es demasiado grande."
	case syntax.ErrInvalidUTF8:
		out.Reason = "El patrón tiene texto que no es UTF-8 válido."
	}
	return out
}

// LooksLikeRegex dice si un texto buscado como literal tiene pinta de expresión regular (para sugerir activarla). Un paréntesis o un
// corchete sueltos no bastan: abundan en el código que se busca tal cual.
func LooksLikeRegex(p string) bool {
	for _, s := range []string{`\b`, `\d`, `\w`, `\s`, `\.`, `\(`, `\)`, `\[`, `\]`, `\{`, `\}`, `\*`, `\+`, `\?`, ".*", ".+", "[a-", "[A-", "[0-", "(?", "(.*"} {
		if strings.Contains(p, s) {
			return true
		}
	}
	if strings.HasPrefix(p, "^") || (strings.HasSuffix(p, "$") && len(p) > 1) {
		return true
	}
	return strings.Contains(strings.ReplaceAll(p, "||", ""), "|")
}
