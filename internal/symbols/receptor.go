package symbols

// El tipo del valor sobre el que se llama un método (`repo.Buscar()`), cuando se sabe con el propio archivo delante
// (docs/diseno/SIMBOLOS.md). Solo ordena y marca las candidatas de un nombre: no quita ninguna y, ante la duda, no dice nada o
// dice «posible». No compila ni ejecuta nada; todo se lee en una pasada sobre el archivo, con topes.

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/ajeno"
)

// Certezas de una candidata elegida por el tipo del valor.
const (
	MatchSure     = "sure"     // el tipo está escrito y es el de esta definición
	MatchPossible = "possible" // el tipo se deduce, pero podría ser otro
)

// Receiver es lo deducido del valor que va delante del punto.
type Receiver struct {
	Value string `json:"value"`             // lo escrito antes del punto
	Type  string `json:"type"`              // el nombre del tipo, sin paquete
	Pkg   string `json:"package,omitempty"` // en Go, la ruta de importación si el tipo es de otro paquete
	sure  bool   // el tipo está escrito sin lugar a dudas
	self  bool   // this, self…: la clase que lo contiene
}

const (
	maxReceiverUses  = 40   // apariciones del nombre que se miran en la línea
	maxReceiverLine  = 2000 // una línea más larga no se analiza
	maxReceiverDecl  = 500  // ni una más larga al buscar la declaración
	maxReceiverBack  = 400  // líneas hacia atrás en las que se busca la declaración
	maxReceiverDepth = 4    // saltos `a := b`, `s.campo`
	maxEnclosing     = 40   // definiciones que se miran para saber en qué clase está la línea
)

// ReceiverAt dice sobre qué tipo se llama `name` en la línea `line` (desde 1) del archivo. Con falso no se sabe: no hay punto,
// hay una cadena de llamadas, varios usos en la línea no coinciden o el tipo no está a la vista.
func ReceiverAt(lang string, src []byte, line int, name string) (Receiver, bool) {
	type visto struct {
		r  Receiver
		ok bool
	}
	v, err := ajeno.Analizar(context.Background(), "symbols.receiver", len(src), ajeno.Tope, ajeno.Plazo, func() (visto, error) {
		r, ok := receiverAtHere(lang, src, line, name)
		return visto{r, ok}, nil
	})
	return v.r, err == nil && v.ok
}

func receiverAtHere(lang string, src []byte, line int, name string) (Receiver, bool) {
	if line < 1 || len(src) > MaxBytes || !ValidName(name) {
		return Receiver{}, false
	}
	text := normalize(src)
	if lang == Go {
		return goReceiver(text, line, name)
	}
	cfg, ok := maskOf(lang)
	if !ok || lang == C || lang == Shell { // sin métodos
		return Receiver{}, false
	}
	lines := strings.Split(mask(text, cfg), "\n")
	if line > len(lines) || len(lines[line-1]) > maxReceiverLine {
		return Receiver{}, false
	}
	value, sep, ok := memberValue(lines[line-1], name)
	// Un archivo en Latin-1 deja bytes sueltos en el valor, y las expresiones de declaredType no los admiten.
	if !ok || !utf8.ValidString(value) {
		return Receiver{}, false
	}
	if isSelf(lang, value, sep) {
		t := enclosingType(lang, text, lines, line)
		if t == "" {
			return Receiver{}, false
		}
		// En JavaScript `this` depende de cómo se llame a la función.
		return Receiver{Value: value, Type: t, sure: lang != JavaScript && lang != TypeScript, self: true}, true
	}
	typed := startsUpper(value)
	if typed && sep == "::" {
		return Receiver{Value: value, Type: value, sure: true}, true
	}
	if t, found, stop := declaredType(lang, lines, line, value); found {
		return Receiver{Value: value, Type: t}, true
	} else if stop {
		return Receiver{}, false
	}
	if typed { // `Tipo.metodo()`: un método de clase, si no es una variable con mayúscula
		return Receiver{Value: value, Type: value}, true
	}
	return Receiver{}, false
}

func startsUpper(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r)
}

func isSelf(lang, value, sep string) bool {
	switch lang {
	case Python:
		return value == "self" || value == "cls"
	case Ruby, Swift:
		return value == "self"
	case Rust:
		return value == "self" || value == "Self"
	case PHP:
		return value == "$this" && (sep == "->" || sep == "?->") || (value == "self" || value == "static") && sep == "::"
	}
	return value == "this" && sep != "::"
}

// memberValue busca en la línea `valor.name` (o `->`, `?.`, `::`) y devuelve el valor; todos los usos tienen que decir lo mismo.
func memberValue(line, name string) (value, sep string, ok bool) {
	uses := 0
	for at := 0; ; {
		i := strings.Index(line[at:], name)
		if i < 0 {
			break
		}
		i += at
		at = i + len(name)
		if i > 0 && isWordByte(line[i-1]) || at < len(line) && isWordByte(line[at]) {
			continue
		}
		before := strings.TrimRight(line[:i], " \t")
		s := ""
		for _, c := range []string{"?->", "->", "::", "?.", "!!.", "!.", "."} {
			if strings.HasSuffix(before, c) {
				s = c
				break
			}
		}
		if s == "" || strings.HasSuffix(before, "..") {
			continue
		}
		before = strings.TrimRight(before[:len(before)-len(s)], " \t")
		start := len(before)
		for start > 0 && isWordByte(before[start-1]) {
			start--
		}
		v, rest := before[start:], strings.TrimRight(before[:start], " \t")
		if v == "" || v[0] >= '0' && v[0] <= '9' { // `f().name`, `xs[0].name`
			return "", "", false
		}
		if strings.HasSuffix(rest, ".") || strings.HasSuffix(rest, "->") || strings.HasSuffix(rest, "::") { // `a.b.name`
			return "", "", false
		}
		if value != "" && value != v {
			return "", "", false
		}
		value, sep = v, s
		if uses++; uses >= maxReceiverUses {
			break
		}
	}
	return value, sep, value != ""
}

// enclosingType es la clase (o el tipo) dentro de la que está la línea.
func enclosingType(lang, text string, masked []string, line int) string {
	syms := Extract(lang, []byte(text))
	seen := 0
	for i := len(syms) - 1; i >= 0 && seen < maxEnclosing; i-- {
		s := syms[i]
		if s.Line > line || s.Line < 1 || s.Line > len(masked) {
			continue
		}
		seen++
		var end int
		switch lang {
		case Python:
			end = indentExtent(masked, s.Line, false)
		case Ruby:
			end = indentExtent(masked, s.Line, true)
		default:
			end = braceExtent(masked, s.Line)
		}
		if end < line {
			continue
		}
		switch s.Kind {
		case KindClass, KindStruct, KindTrait, KindInterface, KindEnum, KindModule:
			return s.Name
		}
		if s.Scope != "" {
			return lastScope(s.Scope)
		}
	}
	return ""
}

// lastScope es el último tramo de un ámbito: `A.B` y `A::B` dan B.
func lastScope(s string) string {
	if i := strings.LastIndexAny(s, ".:\\"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// declaredType busca hacia atrás la línea que declara o asigna `value` con un tipo a la vista. stop: se encontró una asignación
// que no dice el tipo, así que no hay que adivinar.
func declaredType(lang string, lines []string, line int, value string) (typ string, found, stop bool) {
	v := `(?:^|[^\w$.])` + regexp.QuoteMeta(value)
	typed := []*regexp.Regexp{
		regexp.MustCompile(v + `\s*(?::?=)\s*new\s+([\w.\\:]+)`),                                      // x = new T()
		regexp.MustCompile(v + `\s*(?::?=)\s*(?:await\s+)?([A-Z]\w*)(?:::|\.)new\b`),                  // x = T::new(), T.new
		regexp.MustCompile(v + `\s*(?::?=)\s*(?:await\s+)?([A-Z]\w*)\s*(?:<[^<>()]*>)?\s*[({]`),       // x = T(), T{}
		regexp.MustCompile(v + `\??\s*:\s*&?\s*(?:'\w+\s+)?(?:mut\s+)?(?:dyn\s+)?([A-Z]\w*)(?:\b|$)`), // x: T
	}
	switch lang {
	case Java, CSharp, Cpp, PHP: // T x
		typed = append(typed, regexp.MustCompile(`(?:^|[^\w$.])([A-Z]\w*)(?:<[^<>()]*>)?\??(?:\s*[*&]+\s*|\s+)`+
			regexp.QuoteMeta(value)+`\s*(?:[=;,):{]|$)`))
	}
	assigned := regexp.MustCompile(v + `\s*(?::?=)(?:[^=>]|$)`)
	for i := line - 1; i >= 0 && i >= line-1-maxReceiverBack; i-- {
		l := lines[i]
		if len(l) > maxReceiverDecl || !strings.Contains(l, value) {
			continue
		}
		for _, re := range typed {
			if m := re.FindStringSubmatch(l); m != nil {
				if t := lastScope(m[1]); t != "" {
					return t, true, false
				}
			}
		}
		if assigned.MatchString(l) {
			return "", false, true
		}
	}
	return "", false, false
}

// ---------- Go: con el árbol del analizador, que sabe a qué declaración apunta cada nombre ----------

type goFile struct {
	imports map[string]string // nombre con el que se usa → ruta
}

func goReceiver(text string, line int, name string) (Receiver, bool) {
	fset := token.NewFileSet()
	// Con la resolución de nombres del analizador (sin SkipObjectResolution): respeta los ámbitos y las variables tapadas.
	f, _ := parser.ParseFile(fset, "x.go", text, 0)
	if f == nil {
		return Receiver{}, false
	}
	g := goFile{imports: map[string]string{}}
	for _, im := range f.Imports {
		spec, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		local := path.Base(spec)
		if len(local) > 1 && local[0] == 'v' && strings.Trim(local[1:], "0123456789") == "" {
			local = path.Base(path.Dir(spec))
		}
		if im.Name != nil {
			local = im.Name.Name
		}
		g.imports[local] = spec
	}
	var out Receiver
	uses, known := 0, true
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok || !known || uses >= maxReceiverUses || sel.Sel.Name != name || fset.PositionFor(sel.Sel.Pos(), false).Line != line {
			return known
		}
		r, ok := g.value(sel.X, 0)
		if !ok || uses > 0 && (r.Type != out.Type || r.Pkg != out.Pkg) {
			known = false
			return false
		}
		if uses == 0 {
			out = r
		}
		out.sure = out.sure && r.sure
		uses++
		return true
	})
	if out.Value == "" { // `Repo{}.Buscar()`
		out.Value = out.Type
	}
	return out, known && uses > 0
}

// value es el tipo de una expresión, si se ve en el propio archivo.
func (g goFile) value(e ast.Expr, depth int) (Receiver, bool) {
	if depth > maxReceiverDepth {
		return Receiver{}, false
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.value(x.X, depth+1)
	case *ast.StarExpr:
		return g.value(x.X, depth+1)
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return g.value(x.X, depth+1)
		}
	case *ast.CompositeLit:
		return g.named(x.Type, "", true)
	case *ast.TypeAssertExpr:
		return g.named(x.Type, "", true)
	case *ast.CallExpr:
		return g.call(x, 0)
	case *ast.SelectorExpr: // s.campo, con el struct de s declarado en este archivo
		base, ok := g.value(x.X, depth+1)
		if !ok || base.Pkg != "" {
			return Receiver{}, false
		}
		t, ok := g.field(x.X, base, x.Sel.Name, depth)
		if ok {
			t.Value = base.Value + "." + x.Sel.Name
			t.sure = t.sure && base.sure
		}
		return t, ok
	case *ast.Ident:
		return g.ident(x, depth)
	}
	return Receiver{}, false
}

func (g goFile) ident(x *ast.Ident, depth int) (Receiver, bool) {
	obj := x.Obj
	if obj == nil {
		return Receiver{}, false
	}
	switch d := obj.Decl.(type) {
	case *ast.Field:
		return g.named(d.Type, x.Name, true)
	case *ast.TypeSpec: // T.metodo
		return Receiver{Value: x.Name, Type: d.Name.Name, sure: true}, true
	case *ast.ValueSpec:
		if d.Type != nil {
			return g.named(d.Type, x.Name, true)
		}
		i := slices.IndexFunc(d.Names, func(n *ast.Ident) bool { return n.Name == x.Name })
		return g.assigned(x.Name, i, len(d.Names), d.Values, depth)
	case *ast.AssignStmt:
		i := slices.IndexFunc(d.Lhs, func(l ast.Expr) bool { id, ok := l.(*ast.Ident); return ok && id.Name == x.Name })
		return g.assigned(x.Name, i, len(d.Lhs), d.Rhs, depth)
	}
	return Receiver{}, false
}

// assigned es el tipo del valor número i de `a, b := …`.
func (g goFile) assigned(name string, i, n int, values []ast.Expr, depth int) (Receiver, bool) {
	var r Receiver
	ok := false
	switch {
	case i < 0:
	case len(values) == n:
		r, ok = g.value(values[i], depth+1)
	case len(values) == 1:
		switch v := values[0].(type) {
		case *ast.CallExpr:
			r, ok = g.call(v, i)
		case *ast.TypeAssertExpr:
			if i == 0 {
				r, ok = g.named(v.Type, "", true)
			}
		}
	}
	r.Value = name
	return r, ok
}

// call es el tipo del resultado número i de una llamada: el escrito si la función está en este archivo; si no, lo que promete
// su nombre (`NewX`), como «posible».
func (g goFile) call(c *ast.CallExpr, i int) (Receiver, bool) {
	switch fn := c.Fun.(type) {
	case *ast.Ident:
		if fn.Obj == nil {
			if fn.Name == "new" && len(c.Args) == 1 && i == 0 {
				return g.named(c.Args[0], "", true)
			}
			if t, ok := strings.CutPrefix(fn.Name, "New"); ok && i == 0 && startsUpper(t) {
				return Receiver{Type: t}, true
			}
			return Receiver{}, false
		}
		switch d := fn.Obj.Decl.(type) {
		case *ast.TypeSpec: // conversión T(x)
			return Receiver{Type: d.Name.Name, sure: true}, i == 0
		case *ast.FuncDecl:
			if d.Type.Results == nil {
				return Receiver{}, false
			}
			for _, field := range d.Type.Results.List {
				if n := max(len(field.Names), 1); i < n {
					return g.named(field.Type, "", true)
				} else {
					i -= n
				}
			}
		}
	case *ast.SelectorExpr:
		if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Obj == nil && i == 0 {
			if t, ok := strings.CutPrefix(fn.Sel.Name, "New"); ok && startsUpper(t) && g.imports[pkg.Name] != "" {
				return Receiver{Type: t, Pkg: g.imports[pkg.Name]}, true
			}
		}
	}
	return Receiver{}, false
}

// named es el nombre de un tipo escrito: sin puntero ni parámetros. Slices, mapas y parámetros de tipo no tienen métodos aquí.
func (g goFile) named(t ast.Expr, value string, sure bool) (Receiver, bool) {
	for range 8 {
		switch x := t.(type) {
		case *ast.ParenExpr:
			t = x.X
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			if x.Obj != nil {
				if _, param := x.Obj.Decl.(*ast.Field); param {
					return Receiver{}, false
				}
			}
			return Receiver{Value: value, Type: x.Name, sure: sure}, true
		case *ast.SelectorExpr:
			if pkg, ok := x.X.(*ast.Ident); ok && g.imports[pkg.Name] != "" {
				return Receiver{Value: value, Type: x.Sel.Name, Pkg: g.imports[pkg.Name], sure: sure}, true
			}
			return Receiver{}, false
		default:
			return Receiver{}, false
		}
	}
	return Receiver{}, false
}

// field es el tipo de un campo del struct de `base`, si ese struct se declara en el archivo de `x`.
func (g goFile) field(x ast.Expr, base Receiver, field string, depth int) (Receiver, bool) {
	spec := g.typeSpec(x, base.Type, depth)
	if spec == nil {
		return Receiver{}, false
	}
	st, ok := spec.Type.(*ast.StructType)
	if !ok {
		return Receiver{}, false
	}
	for _, f := range st.Fields.List {
		for _, n := range f.Names {
			if n.Name == field {
				return g.named(f.Type, "", true)
			}
		}
	}
	return Receiver{}, false
}

// typeSpec sigue la declaración de x hasta el tipo escrito, para llegar a su struct.
func (g goFile) typeSpec(x ast.Expr, name string, depth int) *ast.TypeSpec {
	if depth > maxReceiverDepth {
		return nil
	}
	id, ok := x.(*ast.Ident)
	if !ok || id.Obj == nil {
		return nil
	}
	var t ast.Node
	switch d := id.Obj.Decl.(type) {
	case *ast.TypeSpec:
		return d
	case *ast.Field:
		t = d.Type
	case *ast.ValueSpec:
		t = d
	case *ast.AssignStmt:
		t = d
	default:
		return nil
	}
	var found *ast.TypeSpec
	seen := 0
	ast.Inspect(t, func(n ast.Node) bool {
		if ref, ok := n.(*ast.Ident); ok && found == nil && ref.Name == name && ref.Obj != nil {
			found, _ = ref.Obj.Decl.(*ast.TypeSpec)
		}
		seen++
		return found == nil && seen < 200
	})
	return found
}

// ---------- marcar las candidatas ----------

// MarkReceiver pone delante las definiciones que son del tipo deducido y dice con qué certeza (Def.Match). from es el archivo
// desde el que se pregunta. Devuelve falso si ninguna candidata es de ese tipo: entonces no toca nada.
func MarkReceiver(defs []Def, from string, r Receiver) bool {
	lang, dir := family(LangOf(from)), path.Dir(from)
	var hits []int
	for i, d := range defs {
		if family(d.Lang) != lang || d.Scope == "" || lastScope(d.Scope) != r.Type {
			continue
		}
		if lang == family(Go) {
			in := path.Dir(d.Path)
			// Un tipo propio es de la misma carpeta; uno importado, de la carpeta en que acaba su ruta.
			if r.Pkg == "" && in != dir || r.Pkg != "" && (in == "." || r.Pkg != in && !strings.HasSuffix(r.Pkg, "/"+in)) {
				continue
			}
		}
		hits = append(hits, i)
	}
	if r.self && lang != family(Go) { // this/self: si está en este archivo, es ese
		if here := slices.DeleteFunc(slices.Clone(hits), func(i int) bool { return defs[i].Path != from }); len(here) > 0 {
			hits = here
		}
	}
	if len(hits) == 0 {
		return false
	}
	match := MatchPossible
	if r.sure && r.Pkg == "" && len(hits) == 1 && (!r.self || defs[hits[0]].Path == from) {
		match = MatchSure
	}
	for _, i := range hits {
		defs[i].Match = match
	}
	slices.SortStableFunc(defs, func(a, b Def) int { return matchRank(a.Match) - matchRank(b.Match) })
	return true
}

func matchRank(m string) int {
	switch m {
	case MatchSure:
		return 0
	case MatchPossible:
		return 1
	}
	return 2
}
