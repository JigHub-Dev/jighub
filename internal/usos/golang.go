package usos

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/textos"
)

// goMod es lo que se lee de un go.mod.
type goMod struct {
	Path     string // ruta del go.mod
	Module   string
	Requires map[string]bool
	Replaced map[string]bool
}

// parseGoMod lee módulo, require y replace, con sus bloques.
func parseGoMod(at, src string) goMod {
	m := goMod{Path: at, Requires: map[string]bool{}, Replaced: map[string]bool{}}
	block := ""
	for _, line := range strings.Split(src, "\n") {
		line, _, _ = strings.Cut(line, "//")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if block != "" {
			if f[0] == ")" {
				block = ""
				continue
			}
			f = append([]string{block}, f...)
		} else if len(f) == 2 && f[1] == "(" {
			block = f[0]
			continue
		}
		if len(f) < 2 {
			continue
		}
		target := strings.Trim(f[1], `"`+"`")
		switch f[0] {
		case "module":
			m.Module = target
		case "require":
			m.Requires[target] = true
		case "replace":
			m.Replaced[target] = true
		}
	}
	return m
}

// goOrigin completa o con el paquete Go de def (contenido defSrc) según el go.mod más cercano. Devuelve por qué no se puede usar
// desde fuera ("" si se puede).
func goOrigin(o *Origin, mods []goMod, defSrc string) string {
	if strings.HasSuffix(o.Path, "_test.go") {
		return o.no(textos.CodigoBuscaNoteGoTestFile)
	}
	if !token.IsExported(o.Name) {
		return o.no(textos.CodigoBuscaNoteGoUnexported)
	}
	f, _ := parser.ParseFile(token.NewFileSet(), "x.go", defSrc, parser.PackageClauseOnly)
	if f == nil || f.Name == nil {
		return o.no(textos.CodigoBuscaNoteGoNoPackage)
	}
	o.goName = f.Name.Name
	if o.goName == "main" {
		return o.no(textos.CodigoBuscaNoteGoMain)
	}
	mod, found := nearest(o.Path, mods, func(m goMod) string { return m.Path })
	if !found || mod.Module == "" {
		return o.no(textos.CodigoBuscaNoteGoNoMod)
	}
	o.goModule, o.Dist = mod.Module, mod.Module
	o.Package = mod.Module
	if rel := relDir(path.Dir(mod.Path), path.Dir(o.Path)); rel != "" {
		o.Package = mod.Module + "/" + rel
	}
	o.Exact = []string{o.Package}
	parts := strings.Split(o.Package, "/")
	if i := slices.Index(parts, "internal"); i >= 0 {
		o.goInside = strings.Join(parts[:i], "/")
	}
	return ""
}

// goUses busca en un archivo Go de otro proyecto. mods son sus go.mod.
func goUses(o *Origin, mods []goMod, file, src string) (File, bool) {
	mod, _ := nearest(file, mods, func(m goMod) string { return m.Path })
	if mod.Module == o.goModule {
		return File{}, false // su propia copia de ese módulo: lo que importa es lo suyo
	}
	if o.goInside != "" && mod.Module != o.goInside && !strings.HasPrefix(mod.Module, o.goInside+"/") {
		return File{}, false // internal/: Go no deja importarlo
	}
	if !strings.Contains(src, `"`+o.Package+`"`) && !strings.Contains(src, "`"+o.Package+"`") {
		return File{}, false
	}
	if isTempl(file) {
		return templUses(o, mod, src)
	}
	fset := token.NewFileSet()
	// Con la resolución de objetos del analizador: un identificador declarado en el archivo tapa al paquete del mismo nombre.
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if f == nil {
		return File{}, false
	}
	res := newFound(src)
	if err != nil {
		res.doubt(dice(textos.CodigoBuscaDoubtPartial))
	}
	aliases, packages, dot := map[string]bool{}, map[string]bool{}, false
	for _, im := range f.Imports {
		spec, _ := strconv.Unquote(im.Path.Value)
		local := path.Base(spec)
		if spec == o.Package {
			local = o.goName
		}
		if im.Name != nil {
			local = im.Name.Name
		}
		if local != "_" && local != "." {
			packages[local] = true
		}
		if spec != o.Package {
			continue
		}
		res.imported(fset.PositionFor(im.Pos(), false).Line)
		switch local {
		case "_":
		case ".":
			dot = true
		default:
			aliases[local] = true
		}
	}
	if len(res.imports) == 0 {
		return File{}, false
	}
	selected := map[*ast.Ident]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			selected[n.Sel] = true
			if n.Sel.Name != o.Name {
				return true
			}
			x, plain := n.X.(*ast.Ident)
			pkg := plain && x.Obj == nil && packages[x.Name]
			line := fset.PositionFor(n.Sel.Pos(), false).Line
			switch {
			case o.Member:
				if !pkg {
					res.maybe = append(res.maybe, line)
				}
			case pkg && aliases[x.Name]:
				res.sure = append(res.sure, line)
			}
		case *ast.Ident:
			if dot && !o.Member && n.Name == o.Name && n.Obj == nil && !selected[n] {
				res.doubt(dice(textos.CodigoBuscaDoubtDotImport))
				res.maybe = append(res.maybe, fset.PositionFor(n.Pos(), false).Line)
			}
		}
		return true
	})
	if o.Member {
		res.doubt(dice(textos.CodigoBuscaDoubtMethodCall))
	}
	return goResult(res, o, mod)
}

// goResult cierra el análisis de un archivo Go o templ con lo que dice su go.mod.
func goResult(res *found, o *Origin, mod goMod) (File, bool) {
	declared := ""
	if mod.Requires[o.goModule] {
		declared = mod.Path
	}
	if mod.Replaced[o.goModule] {
		res.doubt(dice(textos.CodigoBuscaDoubtGoReplace))
	}
	return res.file(o, declared)
}
