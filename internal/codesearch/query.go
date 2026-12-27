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
	"strings"
	"sync/atomic"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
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
	// engine es lo que se pregunta al segundo motor (re2.go); sin Query, no se le pregunta.
	engine jigd.CodeSearchArgs
}

// ErrEmpty es la consulta sin patrón.
var ErrEmpty = idioma.NuevoError(textos.CodigoBuscaEmpty)

// SyntaxError es un patrón inválido, con una explicación y, si ayuda, una sugerencia. Reason y Hint van en español (los leen la API
// y MCP); la web pide Explica.
type SyntaxError struct {
	Pattern          string
	Reason           string
	Hint             string
	reasonEN, hintEN string
}

func (e *SyntaxError) Error() string { return e.Reason }

// Explica es la explicación y la sugerencia en el idioma de ctx.
func (e *SyntaxError) Explica(ctx context.Context) (reason, hint string) {
	return enIdioma(ctx, e.Reason, e.reasonEN), enIdioma(ctx, e.Hint, e.hintEN)
}

func syntaxError(pattern string, reason func(context.Context) string, hint idioma.Texto) *SyntaxError {
	return &SyntaxError{Pattern: pattern, Reason: reason(ctxES), reasonEN: reason(ctxEN), Hint: hint.En(idioma.ES), hintEN: hint.En(idioma.EN)}
}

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
		return nil, syntaxError(o.Pattern, textos.CodigoBuscaRegexOff.T, textos.CodigoBuscaAsText)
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
		return nil, syntaxError(p, func(ctx context.Context) string { return textos.CodigoBuscaPatternLong.T(ctx, MaxPattern) }, idioma.Texto{})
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
	tooBig := syntaxError(p, textos.CodigoBuscaExprBig.T, textos.CodigoBuscaExprBigHint)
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
	if secondMode.Load() != secondOff {
		m.engine = engineQuery(o, tree)
	}
	return m, nil
}

// explain traduce el error del motor de expresiones regulares.
func explain(pattern string, err error) *SyntaxError {
	var se *syntax.Error
	if !errors.As(err, &se) {
		why := err.Error()
		return syntaxError(pattern, func(ctx context.Context) string { return textos.CodigoBuscaRegexBadWhy.T(ctx, why) }, idioma.Texto{})
	}
	frag := se.Expr
	of := func(t idioma.Con1[string]) func(context.Context) string {
		return func(ctx context.Context) string { return t.T(ctx, frag) }
	}
	reason, hint := textos.CodigoBuscaRegexBad.T, idioma.Texto{}
	switch se.Code {
	case syntax.ErrMissingParen:
		reason, hint = textos.CodigoBuscaParenOpen.T, textos.CodigoBuscaParenHint
	case syntax.ErrUnexpectedParen:
		reason, hint = textos.CodigoBuscaParenClose.T, textos.CodigoBuscaParenHint
	case syntax.ErrMissingBracket:
		reason, hint = textos.CodigoBuscaBracketOpen.T, textos.CodigoBuscaBracketHint
	case syntax.ErrMissingRepeatArgument:
		reason, hint = of(textos.CodigoBuscaNothingRepeat), textos.CodigoBuscaRepeatHint
	case syntax.ErrInvalidRepeatOp:
		reason = of(textos.CodigoBuscaRepeatOp)
	case syntax.ErrInvalidRepeatSize:
		reason = of(textos.CodigoBuscaRepeatSize)
	case syntax.ErrInvalidEscape:
		reason = of(textos.CodigoBuscaEscape)
		if strings.HasPrefix(frag, `\`) && len(frag) == 2 && frag[1] >= '1' && frag[1] <= '9' {
			reason, hint = of(textos.CodigoBuscaBackref), textos.CodigoBuscaBackrefHint
		}
	case syntax.ErrTrailingBackslash:
		reason, hint = textos.CodigoBuscaTrailing.T, textos.CodigoBuscaTrailingHint
	case syntax.ErrInvalidCharRange:
		reason = of(textos.CodigoBuscaCharRange)
	case syntax.ErrInvalidCharClass:
		reason = of(textos.CodigoBuscaCharClass)
	case syntax.ErrInvalidPerlOp:
		reason, hint = of(textos.CodigoBuscaPerlOp), textos.CodigoBuscaPerlOpHint
	case syntax.ErrInvalidNamedCapture:
		reason = of(textos.CodigoBuscaGroupName)
	case syntax.ErrNestingDepth:
		reason = textos.CodigoBuscaNesting.T
	case syntax.ErrLarge:
		reason = textos.CodigoBuscaExprBig.T
	case syntax.ErrInvalidUTF8:
		reason = textos.CodigoBuscaNotUTF8.T
	}
	return syntaxError(pattern, reason, hint)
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
