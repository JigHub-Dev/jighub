package symbols

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"jighub/internal/ajeno"
)

// maxExtent es lo más que se sigue una definición buscando dónde acaba.
const maxExtent = 2000

// Extent dice en qué línea (desde 1) acaba la definición que empieza en `line`. Sirve para preguntar a la autoría quién
// escribió alguna de sus líneas. No se guarda: se calcula del texto solo para lo que alguien mira. Si no se puede saber,
// devuelve `line`.
func Extent(lang string, src []byte, line int) int {
	return Extender(lang, src)(line)
}

// Extender es Extent para preguntar muchas veces por el mismo archivo: lo normaliza, analiza y enmascara una sola vez. Quien
// pregunta por cada definición de un archivo usa esta: con Extent, mil definiciones eran mil pasadas enteras.
func Extender(lang string, src []byte) func(line int) int {
	inner, err := ajeno.Analizar(context.Background(), "symbols.extent", len(src), ajeno.Tope, ajeno.Plazo, func() (func(int) int, error) { return extenderHere(lang, src), nil })
	if err != nil {
		return func(line int) int { return line }
	}
	return func(line int) (end int) {
		defer ajeno.Red("symbols.extent", func(error) { end = line })
		return inner(line)
	}
}

func extenderHere(lang string, src []byte) func(line int) int {
	text := normalize(src)
	total := strings.Count(text, "\n") + 1
	var goEnds map[int]int
	if lang == Go {
		goEnds = goExtents(text)
	}
	var lines []string // enmascaradas; solo si hacen falta
	seen := map[int]int{}
	return func(line int) int {
		if line < 1 || line > total {
			return line
		}
		if end, ok := goEnds[line]; ok {
			return end
		}
		if end, ok := seen[line]; ok {
			return end
		}
		if lines == nil {
			masked := text
			if cfg, ok := maskOf(lang); ok {
				masked = mask(text, cfg)
			}
			lines = strings.Split(masked, "\n")
		}
		var end int
		switch lang {
		case Python:
			end = indentExtent(lines, line, false)
		case Ruby:
			end = indentExtent(lines, line, true)
		default:
			end = braceExtent(lines, line)
		}
		seen[line] = end
		return end
	}
}

// goExtents usa el árbol del analizador: por cada línea con el nombre de una declaración, dónde acaba la primera de ellas.
func goExtents(text string) map[int]int {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "x.go", text, parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	// Sin las directivas `//line`: las líneas son las del archivo.
	at := func(p token.Pos) int { return fset.PositionFor(p, false).Line }
	out := map[int]int{}
	put := func(name, end token.Pos) {
		if line := at(name); out[line] == 0 {
			out[line] = at(end)
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name != nil {
				put(d.Name.Pos(), d.End())
			}
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					put(sp.Name.Pos(), sp.End())
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						put(n.Pos(), sp.End())
					}
				}
			}
		}
	}
	return out
}

// braceExtent cuenta llaves desde la línea de la declaración: acaba donde se cierra la primera que abre, o en la propia línea
// (o las que sigan dentro de paréntesis) si no abre ninguna.
func braceExtent(lines []string, line int) int {
	braces, parens, opened := 0, 0, false
	last := min(len(lines), line+maxExtent)
	for i := line - 1; i < last; i++ {
		m := lines[i]
		if i >= line && strings.TrimSpace(m) == "" { // una línea en blanco no decide: así opensLater no la recorre dos veces
			continue
		}
		for k := 0; k < len(m); k++ {
			switch m[k] {
			case '(', '[':
				parens++
			case ')', ']':
				parens = max(parens-1, 0)
			case '{':
				braces++
				if parens == 0 {
					opened = true
				}
			case '}':
				braces = max(braces-1, 0)
			case ';':
				if !opened && braces == 0 && parens == 0 {
					return i + 1
				}
			}
		}
		if braces > 0 || parens > 0 {
			continue
		}
		if opened || !(continues(m) || opensLater(lines[:last], i+1)) {
			return i + 1
		}
	}
	return last
}

// continues dice si la línea, sin llave todavía, deja la declaración a medias (cotas de `where`, una expresión en la siguiente).
func continues(line string) bool {
	t := strings.TrimSpace(line)
	return t == "where" || strings.HasSuffix(t, " where") || strings.HasSuffix(t, ",") || strings.HasSuffix(t, "=") || strings.HasSuffix(t, "=>")
}

// opensLater dice si la siguiente línea con texto sigue la declaración: la llave en su propia línea, o lo que va antes de ella.
func opensLater(lines []string, from int) bool {
	for i := from; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		return t[0] == '{' || t[0] == ':' || strings.HasPrefix(t, "->") || t == "where" || strings.HasPrefix(t, "where ")
	}
	return false
}

// indentExtent: en Python y Ruby el cuerpo son las líneas con más sangría que la declaración (más el `end` de Ruby).
func indentExtent(lines []string, line int, endWord bool) int {
	base := leadIndent(lines[line-1])
	end, parens := line, parenDelta(lines[line-1])
	for i := line; i < min(len(lines), line+maxExtent); i++ {
		m := lines[i]
		t := strings.TrimSpace(m)
		if t == "" {
			continue
		}
		if parens <= 0 && leadIndent(m) <= base {
			if endWord && leadIndent(m) == base && (t == "end" || strings.HasPrefix(t, "end ") || strings.HasPrefix(t, "end.")) {
				return i + 1
			}
			return end
		}
		parens += parenDelta(m)
		end = i + 1
	}
	return end
}
