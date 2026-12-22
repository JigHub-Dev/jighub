package codesearch

import (
	"regexp/syntax"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Need es lo que todo texto que coincide con la expresión tiene que contener: una condición sobre literales, de la forma que
// sabe resolver el índice de trigramas. Es solo una preselección: que un archivo cumpla la condición no dice que coincida,
// pero uno que no la cumple no puede coincidir. Quien decide es el motor de Go.
type Need struct {
	Op   byte // 'l' literal, '&' todos, '|' alguno
	Lit  string
	Fold bool // el literal se busca sin distinguir mayúsculas
	Kids []*Need
}

// Límites de la condición que se manda a SQL.
const (
	minLiteral = 3  // por debajo de un trigrama el índice no ayuda
	maxAnd     = 6  // literales exigidos a la vez: los más largos
	maxOr      = 16 // alternativas de una disyunción; más que eso no se preselecciona
)

// needOf deduce la condición de una expresión ya simplificada. nil es «sin condición».
func needOf(re *syntax.Regexp) *Need {
	switch re.Op {
	case syntax.OpLiteral:
		return litNeed(string(re.Rune), re.Flags&syntax.FoldCase != 0)
	case syntax.OpCapture, syntax.OpPlus:
		return needOf(re.Sub[0])
	case syntax.OpRepeat:
		if re.Min >= 1 {
			return needOf(re.Sub[0])
		}
		return nil
	case syntax.OpConcat:
		return concatNeed(re.Sub)
	case syntax.OpAlternate:
		var kids []*Need
		for _, s := range re.Sub {
			n := needOf(s)
			if n == nil {
				return nil
			}
			kids = append(kids, n)
		}
		if len(kids) > maxOr {
			return nil
		}
		return orNeed(kids)
	}
	return nil
}

func litNeed(lit string, fold bool) *Need {
	if utf8.RuneCountInString(lit) < minLiteral || strings.IndexByte(lit, 0) >= 0 { // PostgreSQL no admite un NUL: sería un error
		return nil
	}
	if fold && !isASCII(lit) {
		// mayúsculas y minúsculas de Unicode: PostgreSQL y Go no pliegan igual (İ, ß, K del Kelvin…); no se arriesga una preselección errónea
		return nil
	}
	if fold {
		lit = strings.ToLower(lit)
	}
	return &Need{Op: 'l', Lit: lit, Fold: fold}
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// concatNeed une los literales contiguos (las aserciones como \b o ^ no consumen texto y no los separan) y exige todos.
func concatNeed(subs []*syntax.Regexp) *Need {
	var parts []*Need
	var run []rune
	runFold := false
	flush := func() {
		if len(run) > 0 {
			if n := litNeed(string(run), runFold); n != nil {
				parts = append(parts, n)
			}
			run = nil
		}
	}
	for _, s := range subs {
		switch s.Op {
		case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
			continue
		case syntax.OpLiteral:
			fold := s.Flags&syntax.FoldCase != 0
			if len(run) > 0 && fold != runFold {
				flush()
			}
			runFold = fold
			run = append(run, s.Rune...)
			continue
		case syntax.OpCapture:
			if len(s.Sub) == 1 && s.Sub[0].Op == syntax.OpLiteral {
				fold := s.Sub[0].Flags&syntax.FoldCase != 0
				if len(run) > 0 && fold != runFold {
					flush()
				}
				runFold = fold
				run = append(run, s.Sub[0].Rune...)
				continue
			}
		}
		flush()
		if n := needOf(s); n != nil {
			parts = append(parts, n)
		}
	}
	flush()
	return andNeed(parts)
}

func andNeed(parts []*Need) *Need {
	var flat []*Need
	for _, p := range parts {
		if p == nil {
			continue
		}
		if p.Op == '&' {
			flat = append(flat, p.Kids...)
		} else {
			flat = append(flat, p)
		}
	}
	switch len(flat) {
	case 0:
		return nil
	case 1:
		return flat[0]
	}
	// los literales más largos filtran más; el resto solo encarece la consulta
	sort.SliceStable(flat, func(i, j int) bool { return weight(flat[i]) > weight(flat[j]) })
	if len(flat) > maxAnd {
		flat = flat[:maxAnd]
	}
	return &Need{Op: '&', Kids: flat}
}

func orNeed(kids []*Need) *Need {
	if len(kids) == 1 {
		return kids[0]
	}
	return &Need{Op: '|', Kids: kids}
}

func weight(n *Need) int {
	if n.Op == 'l' {
		return utf8.RuneCountInString(n.Lit)
	}
	w := 0
	for _, k := range n.Kids {
		if n.Op == '&' {
			w += weight(k)
		} else if w == 0 || weight(k) < w {
			w = weight(k)
		}
	}
	return w
}

// Literals lista los literales de la condición (para pruebas y para explicar la búsqueda).
func (n *Need) Literals() []string {
	if n == nil {
		return nil
	}
	if n.Op == 'l' {
		return []string{n.Lit}
	}
	var out []string
	for _, k := range n.Kids {
		out = append(out, k.Literals()...)
	}
	return out
}

// SQL devuelve la condición sobre la columna `content` y sus argumentos; los parámetros empiezan en $first. Vacío si no hay condición.
func (n *Need) SQL(first int) (string, []any) {
	if n == nil {
		return "", nil
	}
	var args []any
	var build func(n *Need) string
	build = func(n *Need) string {
		switch n.Op {
		case 'l':
			args = append(args, "%"+likeEscape(n.Lit)+"%")
			op := " LIKE "
			if n.Fold {
				op = " ILIKE "
			}
			return "content" + op + "$" + strconv.Itoa(first+len(args)-1)
		default:
			sep := " AND "
			if n.Op == '|' {
				sep = " OR "
			}
			parts := make([]string, len(n.Kids))
			for i, k := range n.Kids {
				parts[i] = build(k)
			}
			return "(" + strings.Join(parts, sep) + ")"
		}
	}
	return build(n), args
}

// likeEscape escapa lo que LIKE trata como comodín (la barra invertida es el escape por defecto de PostgreSQL).
func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
