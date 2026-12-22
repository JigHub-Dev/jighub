package symbols

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// maxExtent es lo más que se sigue una definición buscando dónde acaba.
const maxExtent = 2000

// Extent dice en qué línea (desde 1) acaba la definición que empieza en `line`. Sirve para preguntar a la autoría quién
// escribió alguna de sus líneas. No se guarda: se calcula del texto solo para lo que alguien mira. Si no se puede saber,
// devuelve `line`.
func Extent(lang string, src []byte, line int) int {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if line < 1 || line > strings.Count(text, "\n")+1 {
		return line
	}
	if lang == Go {
		if end, ok := goExtent(text, line); ok {
			return end
		}
	}
	masked := text
	if cfg, ok := maskOf(lang); ok {
		masked = mask(text, cfg)
	}
	lines := strings.Split(masked, "\n")
	switch lang {
	case Python:
		return indentExtent(lines, line, false)
	case Ruby:
		return indentExtent(lines, line, true)
	}
	return braceExtent(lines, line)
}

// goExtent usa el árbol del analizador: la declaración cuyo nombre está en `line`.
func goExtent(text string, line int) (int, bool) {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "x.go", text, parser.SkipObjectResolution)
	if f == nil {
		return 0, false
	}
	at := func(p token.Pos) int { return fset.Position(p).Line }
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name != nil && at(d.Name.Pos()) == line {
				return at(d.End()), true
			}
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					if at(sp.Name.Pos()) == line {
						return at(sp.End()), true
					}
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						if at(n.Pos()) == line {
							return at(sp.End()), true
						}
					}
				}
			}
		}
	}
	return 0, false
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
