package symbols

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"strings"
)

// extractGo recorre las declaraciones de primer nivel con go/parser: funciones, métodos (con su receptor como ámbito), tipos,
// constantes y variables. Si el archivo tiene errores de sintaxis se usa lo que el analizador alcanzó a leer.
func extractGo(text string) []Symbol {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "x.go", text, parser.SkipObjectResolution|parser.ParseComments)
	if f == nil {
		return nil
	}
	lines := strings.Split(text, "\n")
	pos := func(p token.Pos) (int, int) {
		// Sin hacer caso de las directivas `//line` del archivo: con una sin columna, Column llega a 0 y la línea puede ser
		// cualquiera.
		tp := fset.PositionFor(p, false)
		col := tp.Column
		if tp.Line >= 1 && tp.Column >= 1 && tp.Line <= len(lines) {
			col = runeCol(lines[tp.Line-1], tp.Column-1)
		}
		return tp.Line, col
	}
	sigOf := func(p token.Pos, end token.Pos) string {
		a, b := fset.PositionFor(p, false).Offset, fset.PositionFor(end, false).Offset
		if a < 0 || b > len(text) || a >= b {
			return ""
		}
		return shortSig(text[a:b])
	}
	var out []Symbol
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Name == nil || d.Name.Name == "_" {
				continue
			}
			end := d.End()
			if d.Body != nil {
				end = d.Body.Lbrace
			}
			s := Symbol{Name: d.Name.Name, Kind: KindFunc, Sig: sigOf(d.Pos(), end)}
			if d.Recv != nil && len(d.Recv.List) > 0 {
				s.Kind = KindMethod
				s.Scope = recvName(d.Recv.List[0].Type)
			}
			s.Line, s.Col = pos(d.Name.Pos())
			out = append(out, s)
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					kind := KindType
					switch sp.Type.(type) {
					case *ast.StructType:
						kind = KindStruct
					case *ast.InterfaceType:
						kind = KindInterface
					}
					s := Symbol{Name: sp.Name.Name, Kind: kind, Sig: "type " + sp.Name.Name + typeHead(sp)}
					s.Line, s.Col = pos(sp.Name.Pos())
					out = append(out, s)
				case *ast.ValueSpec:
					kind := KindVar
					if d.Tok == token.CONST {
						kind = KindConst
					}
					for _, n := range sp.Names {
						if n.Name == "_" {
							continue
						}
						s := Symbol{Name: n.Name, Kind: kind, Sig: d.Tok.String() + " " + n.Name}
						s.Line, s.Col = pos(n.Pos())
						out = append(out, s)
					}
				}
			}
		}
	}
	return out
}

// typeHead completa la firma de un tipo con lo que ayuda a reconocerlo: «struct», «interface» o el tipo base.
func typeHead(sp *ast.TypeSpec) string {
	sep := " "
	if sp.Assign.IsValid() {
		sep = " = "
	}
	switch t := sp.Type.(type) {
	case *ast.StructType:
		return " struct"
	case *ast.InterfaceType:
		return " interface"
	case *ast.Ident:
		return sep + t.Name
	case *ast.SelectorExpr:
		if x, ok := t.X.(*ast.Ident); ok {
			return sep + x.Name + "." + t.Sel.Name
		}
	case *ast.FuncType:
		return " func"
	case *ast.MapType:
		return " map"
	case *ast.ArrayType:
		return " []"
	}
	return ""
}

// recvName saca el nombre del tipo de un receptor: *T, T, *T[K] → T.
func recvName(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// goIdents devuelve los identificadores de un archivo Go con el escáner del lenguaje, que ya deja fuera comentarios y cadenas.
func goIdents(text string, yield func(name string, line, col int)) {
	fset := token.NewFileSet()
	file := fset.AddFile("x.go", fset.Base(), len(text))
	var sc scanner.Scanner
	sc.Init(file, []byte(text), func(token.Position, string) {}, scanner.ScanComments)
	// las posiciones salen en orden: se avanza por el texto una sola vez para contar la columna en letras
	line, lineStart, at, col := 1, 0, 0, 1
	for {
		p, tok, lit := sc.Scan()
		if tok == token.EOF {
			return
		}
		if tok != token.IDENT {
			continue
		}
		off := min(file.Offset(p), len(text))
		for ; at < off; at++ {
			switch c := text[at]; {
			case c == '\n':
				line, lineStart, col = line+1, at+1, 1
			case c&0xC0 != 0x80 && at >= lineStart:
				col++
			}
		}
		yield(lit, line, col)
	}
}
