package symbols

// Las llamadas de un archivo y la definición que las contiene (docs/diseno/SIMBOLOS.md). En Go se usa el árbol de go/parser;
// en los demás lenguajes, el texto con comentarios y cadenas enmascarados. No compila ni ejecuta nada. Quién llama a quién se
// decide en jerarquia.go.

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/ajeno"
	"jighub/internal/claves"
)

const (
	maxCallsPerFile = 2000 // llamadas que se miran de un archivo
	maxFuncsPerFile = 3000 // definiciones de las que se busca el final
	maxGenericArgs  = 200  // bytes entre `<` y `>` de una llamada genérica
)

// funcSpan es una definición que puede contener llamadas, con la línea en la que acaba.
type funcSpan struct {
	Symbol
	End int
}

// call es un sitio donde se llama a algo.
type call struct {
	name  string
	line  int
	col   int
	sep   string   // "", ".", "->" o "::"
	qual  string   // lo escrito antes de sep, si es un nombre
	pkg   string   // Go: ruta importada, si lo de delante es un paquete
	recv  Receiver // Go: el tipo del valor, si está a la vista
	typed bool     // recv vale
	bare  bool     // sin paréntesis (Ruby): puede ser un campo
	in    int      // índice en funcs de la definición que la contiene; -1, ninguna
	text  string   // la línea, sin sangría, cortada y sin claves
}

type fileCalls struct {
	lang      string
	funcs     []funcSpan
	calls     []call
	goImports map[string]string
	cut       bool // tiene más llamadas de las que se miran
}

// callsIn devuelve las llamadas de un archivo a los nombres que acepta want. Con falso no se pudo analizar.
func callsIn(ctx context.Context, lang string, src []byte, want func(string) bool) (fileCalls, bool) {
	out, err := ajeno.Analizar(ctx, "symbols.calls", len(src), ajeno.Tope, ajeno.Plazo, func() (fileCalls, error) {
		return callsHere(lang, src, want), nil
	})
	return out, err == nil
}

func callsHere(lang string, src []byte, want func(string) bool) fileCalls {
	out := fileCalls{lang: lang}
	if lang == "" || len(src) > MaxBytes {
		return out
	}
	text := normalize(src)
	lines := strings.Split(text, "\n")
	if lang == Go {
		goCalls(&out, text, lines, want)
	} else {
		textCalls(&out, text, lines, want)
	}
	out.show(text)
	return out
}

// show pone el texto de la línea de cada llamada. Se tapa sobre el archivo entero, como al leer una función: el final de una
// clave PEM que comparte línea con una llamada no se reconoce mirando esa línea sola.
func (f *fileCalls) show(text string) {
	if len(f.calls) == 0 {
		return
	}
	masked, whole := claves.RedactFile(text)
	if !whole { // demasiadas claves para taparlas una a una: no se enseña ninguna línea
		return
	}
	lines := strings.Split(masked, "\n")
	// el texto de cada línea, una sola vez
	last, shown := 0, ""
	for i := range f.calls {
		if n := f.calls[i].line; n != last && n >= 1 && n <= len(lines) {
			last, shown = n, lineText(lines[n-1])
		}
		f.calls[i].text = shown
	}
}

func (f *fileCalls) add(c call) bool {
	if len(f.calls) >= maxCallsPerFile {
		f.cut = true
		return false
	}
	f.calls = append(f.calls, c)
	return true
}

// ---------- Go ----------

func goCalls(out *fileCalls, text string, lines []string, want func(string) bool) {
	fset := token.NewFileSet()
	// Con la resolución de nombres: así una variable que tapa a una función no cuenta como llamada a la función.
	f, _ := parser.ParseFile(fset, "x.go", text, 0)
	if f == nil {
		return
	}
	g := goFile{imports: map[string]string{}}
	for _, im := range f.Imports {
		spec := strings.Trim(im.Path.Value, "\"`")
		if im.Name != nil {
			g.imports[im.Name.Name] = spec
			continue
		}
		g.imports[goPackageName(spec)] = spec
	}
	out.goImports = g.imports
	at := func(p token.Pos) (int, int) {
		tp := fset.PositionFor(p, false)
		col := tp.Column
		if tp.Line >= 1 && tp.Column >= 1 && tp.Line <= len(lines) {
			col = runeCol(lines[tp.Line-1], tp.Column-1)
		}
		return tp.Line, col
	}
	visit := func(root ast.Node, in int) {
		ast.Inspect(root, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			c := call{in: in}
			fun := ast.Unparen(ce.Fun)
			switch x := fun.(type) { // f[T](…)
			case *ast.IndexExpr:
				fun = x.X
			case *ast.IndexListExpr:
				fun = x.X
			}
			switch x := fun.(type) {
			case *ast.Ident:
				// Una variable, un parámetro o un tipo (conversión) declarados aquí no son una función del proyecto.
				if x.Obj != nil && x.Obj.Kind != ast.Fun || !want(x.Name) {
					return true
				}
				c.name = x.Name
				c.line, c.col = at(x.Pos())
			case *ast.SelectorExpr:
				if !want(x.Sel.Name) {
					return true
				}
				c.name, c.sep = x.Sel.Name, "."
				c.line, c.col = at(x.Sel.Pos())
				if id, ok := x.X.(*ast.Ident); ok {
					c.qual = id.Name
					if id.Obj == nil {
						c.pkg = g.imports[id.Name]
					}
				}
				if c.pkg == "" {
					c.recv, c.typed = g.value(x.X, 0)
				}
			default:
				return true
			}
			return out.add(c)
		})
	}
	span := func(name *ast.Ident, end token.Pos, kind, scope string) int {
		line, col := at(name.Pos())
		last := fset.PositionFor(end, false).Line
		out.funcs = append(out.funcs, funcSpan{Symbol{Name: name.Name, Kind: kind, Line: line, Col: col, Scope: scope}, last})
		return len(out.funcs) - 1
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name == nil || d.Body == nil {
				continue
			}
			kind, scope := KindFunc, ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				kind, scope = KindMethod, recvName(d.Recv.List[0].Type)
			}
			i := span(d.Name, d.End(), kind, scope)
			sig := d.Body.Lbrace
			a, b := fset.PositionFor(d.Pos(), false).Offset, fset.PositionFor(sig, false).Offset
			if a >= 0 && b <= len(text) && a < b {
				out.funcs[i].Sig = shortSig(text[a:b])
			}
			visit(d.Body, i)
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				v, ok := sp.(*ast.ValueSpec)
				if !ok || len(v.Values) == 0 || len(v.Names) == 0 {
					continue
				}
				i := span(v.Names[0], v.End(), KindVar, "")
				out.funcs[i].Sig = d.Tok.String() + " " + v.Names[0].Name
				for _, val := range v.Values {
					visit(val, i)
				}
			}
		}
	}
}

// goPackageName es el nombre con el que se usa una ruta importada sin alias: su último tramo, sin el `/v2` de versión.
func goPackageName(spec string) string {
	parts := strings.Split(spec, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		return parts[len(parts)-2]
	}
	return last
}

// ---------- los demás lenguajes ----------

// maskTempl solo quita comentarios y cadenas entre comillas dobles: en el texto de una plantilla hay apóstrofos sueltos.
var maskTempl = maskCfg{line: []string{"//"}, block: [][2]string{{"/*", "*/"}}, quotes: `"`}

// notCalls son palabras de los lenguajes que van delante de un paréntesis sin ser una llamada.
var notCalls = set("if", "else", "for", "foreach", "while", "switch", "case", "return", "catch", "do", "function", "def", "fn",
	"func", "fun", "elif", "and", "or", "not", "in", "is", "sizeof", "typeof", "new", "throw", "await", "yield", "with", "match",
	"when", "guard", "using", "lock", "synchronized", "except", "lambda", "assert", "raise", "unless", "until", "then", "fi",
	"done", "esac", "constructor", "super", "this", "self", "class", "static", "public", "private", "protected", "async",
	"export", "import", "from", "let", "var", "const", "mut", "pub", "use", "where", "as", "void", "int", "nameof", "decltype",
	"defined", "alignof", "array", "list", "isset", "empty", "unset", "echo", "print")

// declWords van justo delante del nombre que se está declarando.
var declWords = set("func", "def", "function", "fn", "fun", "sub", "class", "interface", "trait", "struct", "enum", "templ", "record")

func callMask(lang string) (maskCfg, bool) {
	if lang == Templ {
		return maskTempl, true
	}
	return maskOf(lang)
}

// declaresFunc dice si una definición puede contener llamadas. Una constante o variable cuenta si su valor es una función.
func declaresFunc(s Symbol) bool {
	switch s.Kind {
	case KindFunc, KindMethod, KindMacro, KindTempl:
		return true
	case KindConst, KindVar:
		return strings.Contains(s.Sig, "=>") || strings.Contains(s.Sig, "function") || strings.Contains(s.Sig, "lambda")
	}
	return false
}

func textCalls(out *fileCalls, text string, lines []string, want func(string) bool) {
	cfg, ok := callMask(out.lang)
	if !ok {
		return
	}
	masked := strings.Split(mask(text, cfg), "\n")
	if len(masked) != len(lines) {
		return
	}
	syms := extractHere(out.lang, []byte(text))
	// dónde está cada declaración: su nombre no es una llamada
	type pos struct {
		line, col int
	}
	declared := map[pos]bool{}
	ends := extenderHere(out.lang, []byte(text))
	for _, s := range syms {
		declared[pos{s.Line, s.Col}] = true
		if declaresFunc(s) && len(out.funcs) < maxFuncsPerFile {
			out.funcs = append(out.funcs, funcSpan{s, ends(s.Line)})
		}
	}
	var open []int // definiciones abiertas en la línea que se mira, de fuera adentro
	next := 0
	for n, m := range masked {
		line := n + 1
		for next < len(out.funcs) && out.funcs[next].Line <= line {
			open = append(open, next)
			next++
		}
		for len(open) > 0 && out.funcs[open[len(open)-1]].End < line {
			open = open[:len(open)-1]
		}
		in := -1
		if len(open) > 0 {
			in = open[len(open)-1]
		}
		for a := 0; a < len(m); {
			if !isWordByte(m[a]) {
				a++
				continue
			}
			b := a + 1
			for b < len(m) && isWordByte(m[b]) {
				b++
			}
			start := a
			a = b
			name := m[start:b]
			if name[0] >= '0' && name[0] <= '9' || len(name) > 120 || notCalls[name] || !want(name) {
				continue
			}
			c, ok := callAt(out.lang, m, start, b, in)
			if !ok {
				continue
			}
			c.name, c.line, c.col, c.in = name, line, runeCol(lines[n], start), in
			if declared[pos{c.line, c.col}] {
				continue
			}
			if !out.add(c) {
				return
			}
		}
	}
}

// callAt decide si el nombre m[start:end] se está llamando, y sobre qué.
func callAt(lang, m string, start, end, in int) (call, bool) {
	var c call
	before := strings.TrimRight(m[:start], " \t")
	for _, sep := range []string{"?->", "?.", "!.", "->", "::", "."} {
		if strings.HasSuffix(before, sep) {
			c.sep = sep
			switch sep {
			case "?->":
				c.sep = "->"
			case "?.", "!.":
				c.sep = "."
			}
			head := strings.TrimRight(before[:len(before)-len(sep)], " \t")
			i := len(head)
			for i > 0 && isWordByte(head[i-1]) && len(head)-i < 120 {
				i--
			}
			c.qual = head[i:]
			break
		}
	}
	// `func nombre(`, `def nombre`: se está declarando
	i := len(before)
	for i > 0 && isWordByte(before[i-1]) && len(before)-i < 16 {
		i--
	}
	prev := before[i:]
	if declWords[prev] {
		return c, false
	}
	rest := strings.TrimLeft(m[end:], " \t")
	if lang == Shell {
		return c, shellCommand(before, rest)
	}
	// En los lenguajes de C, `Tipo nombre(…);` fuera de una función es un prototipo.
	if in < 0 && c.sep == "" && prev != "" && prev != "return" && prev != "new" {
		switch lang {
		case C, Cpp, Java, CSharp:
			return c, false
		}
	}
	switch {
	case strings.HasPrefix(rest, "("):
		return c, true
	case lang == Rust && (strings.HasPrefix(rest, "!(") || strings.HasPrefix(rest, "![") || strings.HasPrefix(rest, "!{")):
		return c, true
	case lang == Rust && strings.HasPrefix(rest, "::<"):
		return c, genericCall(rest[2:])
	case strings.HasPrefix(rest, "<"):
		switch lang {
		case TypeScript, Java, CSharp, Cpp, Kotlin, Swift:
			if genericCall(rest) {
				return c, true
			}
		}
	case strings.HasPrefix(rest, "{") && c.sep == "." && (lang == Kotlin || lang == Swift || lang == Ruby):
		return c, true
	}
	// <Componente /> en JSX
	if (lang == JavaScript || lang == TypeScript) && strings.HasSuffix(before, "<") && upperFirst(m[start:end]) &&
		(rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, ">") || (end < len(m) && m[end] == ' ')) {
		// `a < B` es una comparación: en JSX el `<` va tras `(`, `{`, `>`, `&&`, `?`, `:` o al principio
		head := strings.TrimRight(before[:len(before)-1], " \t")
		if head == "" || strings.HasSuffix(head, "return") || strings.ContainsRune("({>&?:,=|", rune(head[len(head)-1])) {
			return c, true
		}
	}
	if lang == Ruby && c.sep == "." && (!strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "==")) {
		c.bare = true
		return c, true
	}
	return c, false
}

func upperFirst(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r)
}

// genericCall dice si s, que empieza por `<`, es una lista de tipos seguida de `(`. Solo se mira la línea.
func genericCall(s string) bool {
	depth := 0
	for i := 0; i < len(s) && i < maxGenericArgs; i++ {
		switch ch := s[i]; {
		case ch == '<':
			depth++
		case ch == '>':
			depth--
			if depth == 0 {
				return strings.HasPrefix(strings.TrimLeft(s[i+1:], " \t"), "(")
			}
		case isWordByte(ch) || strings.IndexByte(" ,.[]?:&*", ch) >= 0:
		default:
			return false
		}
	}
	return false
}

// shellCommand dice si la palabra está donde la shell espera una orden.
func shellCommand(before, rest string) bool {
	if strings.HasPrefix(rest, "=") || strings.HasPrefix(rest, "(") {
		return false
	}
	if before == "" || strings.HasSuffix(before, "$(") {
		return true
	}
	if strings.ContainsRune(";|&!{`", rune(before[len(before)-1])) {
		return true
	}
	words := strings.Fields(before)
	return len(words) > 0 && slices.Contains([]string{"then", "do", "else", "if", "while", "until", "time"}, words[len(words)-1])
}
