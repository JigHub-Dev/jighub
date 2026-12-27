package codesearch

// Lo que se pregunta al segundo motor. RE2 de Go y la regex de Rust no leen igual \w, \d, \s, \b, [a&&b] o a{,3}: una
// expresión regular se vuelve a escribir desde el árbol que analizó Go, con cada cosa explícita.

import (
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"

	"jighub/internal/jigd"
)

// maxEngineRegex es lo más que `code_search` admite de expresión.
const maxEngineRegex = 64 << 10

// never no coincide con nada.
const never = `[^\x{0}-\x{10FFFF}]`

// engineQuery es el texto de la búsqueda o y cómo leerlo; sin Query, al segundo motor no se le pregunta.
func engineQuery(o Options, tree *syntax.Regexp) jigd.CodeSearchArgs {
	if !o.Regex && !o.Word {
		return jigd.CodeSearchArgs{Query: o.Pattern, Case: o.CaseSensitive}
	}
	var b strings.Builder
	writeRust(&b, tree)
	if b.Len() > maxEngineRegex {
		return jigd.CodeSearchArgs{}
	}
	// Dónde no se distinguen mayúsculas va dicho en la expresión.
	return jigd.CodeSearchArgs{Query: b.String(), Regex: true, Case: true}
}

// uncaptured quita los grupos de captura, que al motor no le hacen falta.
func uncaptured(re *syntax.Regexp) *syntax.Regexp {
	for re.Op == syntax.OpCapture {
		re = re.Sub[0]
	}
	return re
}

func writeGroup(b *strings.Builder, re *syntax.Regexp) {
	b.WriteString("(?:")
	writeRust(b, re)
	b.WriteByte(')')
}

func writeRust(b *strings.Builder, re *syntax.Regexp) {
	switch re.Op {
	case syntax.OpNoMatch:
		b.WriteString(never)
	case syntax.OpEmptyMatch:
		b.WriteString("(?:)")
	case syntax.OpLiteral:
		writeLiteral(b, re)
	case syntax.OpCharClass:
		writeClass(b, re.Rune)
	case syntax.OpAnyCharNotNL:
		b.WriteByte('.')
	case syntax.OpAnyChar:
		b.WriteString("(?s:.)")
	case syntax.OpBeginLine, syntax.OpBeginText: // se busca línea por línea: son lo mismo
		b.WriteString("(?m:^)")
	case syntax.OpEndLine, syntax.OpEndText:
		b.WriteString("(?m:$)")
	case syntax.OpWordBoundary:
		b.WriteString(`(?-u:\b)`)
	case syntax.OpNoWordBoundary:
		b.WriteString(`(?-u:\B)`)
	case syntax.OpCapture:
		writeRust(b, re.Sub[0])
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		sub := uncaptured(re.Sub[0])
		switch {
		case sub.Op == syntax.OpCharClass, sub.Op == syntax.OpAnyChar, sub.Op == syntax.OpAnyCharNotNL, sub.Op == syntax.OpLiteral && len(sub.Rune) == 1:
			writeRust(b, sub)
		default:
			writeGroup(b, sub)
		}
		switch {
		case re.Op == syntax.OpStar:
			b.WriteByte('*')
		case re.Op == syntax.OpPlus:
			b.WriteByte('+')
		case re.Op == syntax.OpQuest:
			b.WriteByte('?')
		case re.Max == re.Min:
			fmt.Fprintf(b, "{%d}", re.Min)
		case re.Max < 0:
			fmt.Fprintf(b, "{%d,}", re.Min)
		default:
			fmt.Fprintf(b, "{%d,%d}", re.Min, re.Max)
		}
		if re.Flags&syntax.NonGreedy != 0 {
			b.WriteByte('?')
		}
	case syntax.OpConcat:
		for _, s := range re.Sub {
			if s = uncaptured(s); s.Op == syntax.OpAlternate {
				writeGroup(b, s)
			} else {
				writeRust(b, s)
			}
		}
	case syntax.OpAlternate:
		for i, s := range re.Sub {
			if i > 0 {
				b.WriteByte('|')
			}
			writeRust(b, s)
		}
	}
}

// Una mitad suelta de un par UTF-16 no sale en ningún texto, y Rust no deja nombrarla.
const surrogateMin, surrogateMax = 0xD800, 0xDFFF

func writeLiteral(b *strings.Builder, re *syntax.Regexp) {
	fold := re.Flags&syntax.FoldCase != 0
	if fold {
		b.WriteString("(?i:")
	}
	for _, r := range re.Rune {
		switch {
		case r >= surrogateMin && r <= surrogateMax:
			b.WriteString(never)
		case r < ' ' || r == 0x7f:
			fmt.Fprintf(b, `\x{%X}`, r)
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	if fold {
		b.WriteByte(')')
	}
}

// writeClass escribe los rangos (de dos en dos) de una clase, que Go ya trae con sus mayúsculas y negaciones resueltas.
func writeClass(b *strings.Builder, ranges []rune) {
	var in strings.Builder
	for i := 0; i+1 < len(ranges); i += 2 {
		lo, hi := ranges[i], ranges[i+1]
		if lo >= surrogateMin && lo <= surrogateMax {
			lo = surrogateMax + 1
		}
		if hi >= surrogateMin && hi <= surrogateMax {
			hi = surrogateMin - 1
		}
		if lo > hi {
			continue
		}
		fmt.Fprintf(&in, `\x{%X}`, lo)
		if hi > lo {
			fmt.Fprintf(&in, `-\x{%X}`, hi)
		}
	}
	if in.Len() == 0 {
		b.WriteString(never)
		return
	}
	b.WriteByte('[')
	b.WriteString(in.String())
	b.WriteByte(']')
}
