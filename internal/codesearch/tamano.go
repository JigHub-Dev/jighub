package codesearch

// Lo que cuesta un patrón se calcula antes de gastarlo: syntax.Parse, Simplify y Compile reservan memoria y núcleo según lo que
// el patrón PIDE, no según lo que mide (quinientos bytes bastan para pedir cientos de megas).

import (
	"regexp/syntax"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// maxFoldedRunes: con (?i), syntax.Parse recorre una a una las runas de cada rango de una clase. Caben dos rangos de casi todo
	// Unicode.
	maxFoldedRunes = 1 << 18
	// maxUnicodeClasses: cada \p{…} copia su tabla entera (unos 20 KB las grandes).
	maxUnicodeClasses = 20
	// sizeCeiling es donde se deja de sumar: mucho más que maxProgram y sin desbordar al multiplicar por las 1000 de una repetición.
	sizeCeiling = 1 << 20
	// minFold y maxFold son los de regexp/syntax: fuera de ellos un rango no se recorre.
	minFold, maxFold = 0x41, 0x1e943
)

// parseTooCostly dice, sin analizarla, si analizar la expresión costaría demasiado. Cuenta de más antes que de menos: mira los
// rangos `a-z` estén o no dentro de corchetes.
func parseTooCostly(expr string) bool {
	// Las dos piezas anteriores: la runa que puede abrir un rango y el guion sin escapar que lo une.
	lo, prev := rune(-1), rune(-1)
	dash := false
	folded, classes := 0, 0
	for len(expr) > 0 {
		r, n, raw := classRune(expr)
		if n >= 2 && expr[0] == '\\' && (expr[1] == 'p' || expr[1] == 'P') {
			classes++
		}
		expr = expr[n:]
		if dash && lo >= 0 && r > lo && !(lo <= minFold && r >= maxFold) {
			if a, b := max(lo, minFold), min(r, maxFold); b >= a {
				folded += int(b-a) + 1
			}
		}
		lo, dash, prev = prev, raw && r == '-', r
		if folded > maxFoldedRunes || classes > maxUnicodeClasses {
			return true
		}
	}
	return false
}

// classRune lee lo que sigue como lo lee syntax.Parse dentro de una clase: la runa (-1 si no es una sola), sus bytes y si iba sin
// escapar. Un escape mal formado ocupa solo dos bytes, para no tragarse lo que venga detrás.
func classRune(s string) (r rune, n int, raw bool) {
	if s[0] != '\\' || len(s) == 1 {
		r, n = utf8.DecodeRuneInString(s)
		return r, n, true
	}
	switch c := s[1]; {
	case c == 'x':
		if len(s) > 2 && s[2] == '{' {
			if end := strings.IndexByte(s, '}'); end > 3 {
				if v, err := strconv.ParseUint(s[3:end], 16, 32); err == nil && v <= utf8.MaxRune {
					return rune(v), end + 1, false
				}
			}
		} else if len(s) >= 4 {
			if v, err := strconv.ParseUint(s[2:4], 16, 32); err == nil {
				return rune(v), 4, false
			}
		}
		return -1, 2, false
	case c >= '0' && c <= '7':
		v, i := rune(0), 1
		for ; i < len(s) && i < 4 && s[i] >= '0' && s[i] <= '7'; i++ {
			v = v*8 + rune(s[i]-'0')
		}
		return v, i, false
	case c == 'p' || c == 'P':
		if len(s) > 2 && s[2] == '{' {
			if end := strings.IndexByte(s, '}'); end > 0 && end < 48 && !strings.ContainsAny(s[2:end], `\[`) {
				return -1, end + 1, false
			}
			return -1, 2, false
		}
		if len(s) > 2 {
			_, size := utf8.DecodeRuneInString(s[2:])
			return -1, 2 + size, false
		}
		return -1, 2, false
	case c == 'a' || c == 'f' || c == 'n' || c == 'r' || c == 't' || c == 'v':
		return 0, 2, false // todas quedan por debajo de minFold
	case c < utf8.RuneSelf && !isAlnum(c):
		return rune(c), 2, false
	}
	return -1, 2, false
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// programSize es cuántas instrucciones tendrá el programa de un árbol recién analizado, con las repeticiones ya expandidas, sin
// construirlo. Sigue a Simplify y syntax.Compile (tamano_test.go lo compara); pasado sizeCeiling deja de sumar.
func programSize(re *syntax.Regexp) int {
	n, _ := nodeSize(re)
	return min(n+2, sizeCeiling) // más las instrucciones de fallo y de coincidencia
}

// nodeSize da las instrucciones de un nodo y si puede coincidir con nada (un `*` sobre algo así cuesta una más).
func nodeSize(re *syntax.Regexp) (size int, empty bool) {
	switch re.Op {
	case syntax.OpLiteral:
		return max(len(re.Rune), 1), len(re.Rune) == 0
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL, syntax.OpNoMatch:
		return 1, false
	case syntax.OpCapture:
		n, e := nodeSize(re.Sub[0])
		return min(n+2, sizeCeiling), e
	case syntax.OpStar:
		n, e := nodeSize(re.Sub[0])
		return min(n+star(e), sizeCeiling), true
	case syntax.OpPlus:
		n, e := nodeSize(re.Sub[0])
		return min(n+1, sizeCeiling), e
	case syntax.OpQuest:
		n, _ := nodeSize(re.Sub[0])
		return min(n+1, sizeCeiling), true
	case syntax.OpRepeat:
		if re.Max == 0 {
			return 1, true
		}
		n, e := nodeSize(re.Sub[0])
		switch {
		case re.Max < 0 && re.Min == 0: // x{0,} es x*
			return min(n+star(e), sizeCeiling), true
		case re.Max < 0: // x{3,} es xxx+
			return min(re.Min*n+1, sizeCeiling), e
		}
		// x{2,5} es xx(x(x(x)?)?)?: cada copia opcional lleva su bifurcación
		return min(re.Min*n+(re.Max-re.Min)*(n+1), sizeCeiling), e || re.Min == 0
	case syntax.OpConcat, syntax.OpAlternate:
		alt := re.Op == syntax.OpAlternate
		empty = !alt
		for i, sub := range re.Sub {
			n, e := nodeSize(sub)
			if alt {
				empty = empty || e
				if i > 0 {
					n++
				}
			} else {
				empty = empty && e
			}
			size = min(size+n, sizeCeiling)
		}
		return max(size, 1), empty
	}
	return 1, true // vacío, anclas y límites de palabra
}

func star(subEmpty bool) int {
	if subEmpty {
		return 2
	}
	return 1
}
