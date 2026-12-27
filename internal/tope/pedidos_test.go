package tope

// Lend y TryLend no recortan: lo que pasa del fondo de las peticiones no cabe nunca y el trabajo falla siempre. Aquí se lee el
// código del servidor y cada préstamo, también uno nuevo, tiene que dejar ver su tope: una constante o un min con Max() que
// quepa en el reparto mínimo.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type sources struct {
	fset  *token.FileSet
	pool  int64                              // lo más que se presta con el reparto mínimo
	files map[string]*ast.File               // por ruta desde la raíz del módulo
	decls map[string]map[string]*declaration // por carpeta y nombre: constantes y funciones de paquete
	seen  map[*declaration]bool              // para no dar vueltas
}

type declaration struct {
	file  *ast.File
	dir   string
	value ast.Expr      // constante
	fn    *ast.FuncDecl // función sin receptor
}

// scope es dónde se mira una expresión: su archivo, su función y la posición desde la que se usa.
type scope struct {
	file *ast.File
	dir  string
	fn   *ast.FuncDecl
	at   token.Pos
}

func newSources(pool int64) *sources {
	return &sources{fset: token.NewFileSet(), pool: pool, files: map[string]*ast.File{},
		decls: map[string]map[string]*declaration{}, seen: map[*declaration]bool{}}
}

func (s *sources) add(name string, src any) error {
	f, err := parser.ParseFile(s.fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	s.files[name] = f
	dir := path.Dir(name)
	if s.decls[dir] == nil {
		s.decls[dir] = map[string]*declaration{}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				s.decls[dir][d.Name.Name] = &declaration{file: f, dir: dir, fn: d}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.CONST && len(v.Values) == len(v.Names) {
					for i, n := range v.Names {
						s.decls[dir][n.Name] = &declaration{file: f, dir: dir, value: v.Values[i]}
					}
				}
			}
		}
	}
	return nil
}

// unbounded devuelve los préstamos de los que no se ve un tope que quepa, y cuántos préstamos hay.
func (s *sources) unbounded() (bad []string, loans int) {
	for _, name := range slices.Sorted(maps.Keys(s.files)) {
		f := s.files[name]
		for _, d := range f.Decls {
			fn, _ := d.(*ast.FuncDecl)
			called := map[*ast.SelectorExpr]bool{}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					sel, ok := n.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					arg := map[string]int{"Lend": 1, "TryLend": 0}
					i, loan := arg[sel.Sel.Name]
					if !loan || len(n.Args) != i+1 {
						return true
					}
					called[sel] = true
					loans++
					v, ok := s.bound(scope{file: f, dir: path.Dir(name), fn: fn, at: n.Pos()}, n.Args[i])
					switch {
					case !ok:
						bad = append(bad, fmt.Sprintf("%s: no se ve el tope de lo que presta %s", s.fset.Position(n.Pos()), sel.Sel.Name))
					case v > s.pool:
						bad = append(bad, fmt.Sprintf("%s: %s pide hasta %d MB y con el reparto mínimo se prestan %d", s.fset.Position(n.Pos()), sel.Sel.Name, v>>20, s.pool>>20))
					}
				case *ast.SelectorExpr:
					if (n.Sel.Name == "Lend" || n.Sel.Name == "TryLend") && !called[n] {
						bad = append(bad, fmt.Sprintf("%s: %s pasado como valor, sin ver cuánto pide", s.fset.Position(n.Pos()), n.Sel.Name))
					}
				}
				return true
			})
		}
	}
	return bad, loans
}

// bound es lo más que puede valer e; false si desde el código no se sabe. Lo que se resta se supone que no es negativo.
func (s *sources) bound(in scope, e ast.Expr) (int64, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		n, err := strconv.ParseInt(e.Value, 0, 64)
		return n, err == nil
	case *ast.ParenExpr:
		return s.bound(in, e.X)
	case *ast.Ident:
		return s.named(in, e.Name)
	case *ast.SelectorExpr: // constante de otro paquete del módulo
		pkg, ok := e.X.(*ast.Ident)
		if !ok {
			return 0, false
		}
		for _, imp := range in.file.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			local := path.Base(p)
			if imp.Name != nil {
				local = imp.Name.Name
			}
			if dir, ours := strings.CutPrefix(p, "jighub/"); ours && local == pkg.Name {
				return s.declared(s.decls[dir][e.Sel.Name])
			}
		}
		return 0, false
	case *ast.BinaryExpr:
		x, okx := s.bound(in, e.X)
		if e.Op == token.SUB {
			return x, okx
		}
		y, oky := s.bound(in, e.Y)
		ok := okx && oky
		switch e.Op {
		case token.ADD:
			return x + y, ok
		case token.MUL:
			return x * y, ok
		case token.SHL:
			return x << y, ok
		case token.QUO:
			if y != 0 {
				return x / y, ok
			}
		}
		return 0, false
	case *ast.CallExpr:
		return s.call(in, e)
	}
	return 0, false
}

func (s *sources) call(in scope, e *ast.CallExpr) (int64, bool) {
	if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
		return s.pool, sel.Sel.Name == "Max" && len(e.Args) == 0 // tope.Memory.Max
	}
	name, ok := e.Fun.(*ast.Ident)
	if !ok || len(e.Args) == 0 {
		return 0, false
	}
	switch name.Name {
	case "int", "int64":
		return s.bound(in, e.Args[0])
	case "min", "max":
		var got []int64
		for _, a := range e.Args {
			if v, ok := s.bound(in, a); ok {
				got = append(got, v)
			}
		}
		if name.Name == "min" && len(got) > 0 {
			return slices.Min(got), true
		}
		if name.Name == "max" && len(got) == len(e.Args) {
			return slices.Max(got), true
		}
		return 0, false
	}
	d := s.decls[in.dir][name.Name] // una función del paquete: el mayor de sus return
	if d == nil || d.fn == nil || d.fn.Body == nil || s.seen[d] {
		return 0, false
	}
	s.seen[d] = true
	defer delete(s.seen, d)
	var most int64
	all, returns := true, 0
	ast.Inspect(d.fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			returns++
			if len(n.Results) != 1 {
				all = false
				return false
			}
			v, ok := s.bound(scope{file: d.file, dir: d.dir, fn: d.fn, at: n.Pos()}, n.Results[0])
			most, all = max(most, v), all && ok
		}
		return true
	})
	return most, all && returns > 0
}

// named sigue un nombre: la última asignación antes de usarlo, que no puede estar en una rama que el uso no comparte; si la
// función no lo asigna, la constante del paquete.
func (s *sources) named(in scope, name string) (int64, bool) {
	var value ast.Expr
	var at token.Pos
	found, certain := false, false
	if in.fn != nil && in.fn.Body != nil {
		var blocks []ast.Node // bloques y ramas de switch y select
		var stack []ast.Node
		ast.Inspect(in.fn, func(n ast.Node) bool {
			if n == nil {
				if len(blocks) > 0 && blocks[len(blocks)-1] == stack[len(stack)-1] {
					blocks = blocks[:len(blocks)-1]
				}
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			set := func(lhs []ast.Expr, rhs []ast.Expr, plain bool) {
				for i, l := range lhs {
					if id, ok := l.(*ast.Ident); !ok || id.Name != name || n.Pos() >= in.at || n.Pos() < at {
						continue
					}
					found, at, value = true, n.Pos(), nil
					if plain && len(lhs) == len(rhs) {
						value = rhs[i]
					}
					b := blocks[len(blocks)-1]
					certain = b.Pos() <= in.at && in.at < b.End()
				}
			}
			switch n := n.(type) {
			case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
				blocks = append(blocks, n)
			case *ast.AssignStmt:
				set(n.Lhs, n.Rhs, n.Tok == token.ASSIGN || n.Tok == token.DEFINE)
			case *ast.IncDecStmt:
				set([]ast.Expr{n.X}, nil, false)
			case *ast.ValueSpec:
				lhs := make([]ast.Expr, len(n.Names))
				for i, id := range n.Names {
					lhs[i] = id
				}
				set(lhs, n.Values, true)
			}
			return true
		})
		for _, p := range in.fn.Type.Params.List {
			for _, id := range p.Names {
				if id.Name == name && !found {
					return 0, false
				}
			}
		}
	}
	if !found {
		return s.declared(s.decls[in.dir][name])
	}
	if !certain || value == nil {
		return 0, false
	}
	in.at = at // lo de la derecha se mira desde antes de esta asignación
	return s.bound(in, value)
}

func (s *sources) declared(d *declaration) (int64, bool) {
	if d == nil || d.value == nil || s.seen[d] {
		return 0, false
	}
	s.seen[d] = true
	defer delete(s.seen, d)
	return s.bound(scope{file: d.file, dir: d.dir}, d.value)
}

func TestNingunPrestamoPasaDelRepartoMinimo(t *testing.T) {
	s := newSources(NewMemory(MinTotal).Max())
	root := filepath.Join("..", "..")
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			name, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			src, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return s.add(filepath.ToSlash(name), src)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	bad, loans := s.unbounded()
	for _, b := range bad {
		t.Error(b)
	}
	if loans < 8 {
		t.Errorf("solo se vieron %d préstamos: la prueba no está leyendo el código", loans)
	}
}

// Lo que la prueba de arriba tiene que rechazar, y lo que no.
func TestElLectorDePrestamosSabeFallar(t *testing.T) {
	s := newSources(NewMemory(MinTotal).Max())
	err := s.add("p/a.go", `package p

const big = 160 << 20
const small = 64 << 20

func fixed()           { m.TryLend(big) }
func asked(n int64)    { m.TryLend(n) }
func branch(c bool)    { x := int64(small); if c { x = load() }; m.TryLend(x) }
func grown()           { x := int64(small); x += load(); m.Lend(ctx, x) }
func passed()          { run(m.TryLend) }
func unclipped(n int)  { m.TryLend(grow(n)) }
func grow(n int) int64 { return int64(n) * 512 }

func ok(n int64)       { m.TryLend(small); x := n; x = min(x, m.Max()-small); m.Lend(ctx, x); m.TryLend(clip(n)) }
func clip(n int64) int64 { return min(n, max(m.Max()-small, 0)) }
`)
	if err != nil {
		t.Fatal(err)
	}
	bad, loans := s.unbounded()
	var lines []string
	for _, b := range bad {
		lines = append(lines, strings.Split(b, ":")[1])
	}
	if got := strings.Join(lines, " "); got != "6 7 8 9 10 11" || loans != 8 {
		t.Errorf("rechazados en las líneas %q de %d préstamos: %q", got, loans, bad)
	}
}
