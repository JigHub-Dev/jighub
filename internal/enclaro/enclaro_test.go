package enclaro_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/enclaro"
	"jighub/migrations"
)

var (
	reCheck = regexp.MustCompile(`(?i)\b(state|status|verdict|outcome|result|visibility)\s+(?:NOT\s+)?IN\s*\(\s*('[^)]*)\)`)
	reValor = regexp.MustCompile(`'([^']*)'`)
)

// Códigos que ya se leen en español: salen tal cual. Uno nuevo en inglés no va aquí, va a enclaro.Codigos.
var yaEnEspanol = map[string]bool{}

func init() {
	for _, v := range strings.Fields("abierta abierto aceptada aceptado activa activo anulada aprobada autorizado borrador " +
		"caducado cancelada cancelado cerrada correcto descartado fallida fallido hecha impagada nueva pagada pausado " +
		"pedido pendiente privado prueba publicado publico rechazada rechazado resuelto retirado revertido secreto " +
		"simulado soltado vencida vista mantenida restaurada retirada") {
		yaEnEspanol[v] = true
	}
}

// Cada estado que admite la base de datos tiene nombre en español: una migración que añada uno obliga a ponerlo.
func TestLosEstadosDeLaBaseSeDicenEnEspanol(t *testing.T) {
	nombres, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	vistos := 0
	for _, archivo := range nombres {
		sql, err := fs.ReadFile(migrations.FS, archivo)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range reCheck.FindAllStringSubmatch(string(sql), -1) {
			columna := strings.ToLower(m[1])
			for _, v := range reValor.FindAllStringSubmatch(m[2], -1) {
				vistos++
				codigo := v[1]
				switch {
				case codigo == "" || yaEnEspanol[codigo]:
				case columna == "visibility":
					if enclaro.Visibilidad(codigo) == codigo {
						t.Errorf("%s: la visibilidad %q no tiene nombre en español (enclaro.Visibilidad)", archivo, codigo)
					}
				default:
					if _, ok := enclaro.Codigos[codigo]; !ok {
						t.Errorf("%s: %s %q no tiene nombre en español (enclaro.Codigos)", archivo, columna, codigo)
					}
				}
			}
		}
	}
	if vistos == 0 {
		t.Fatal("no se leyó ningún valor de las migraciones")
	}
}

// Un código en inglés no puede quedarse igual en ninguna de sus dos formas («error» se dice igual en los dos idiomas).
func TestNingunCodigoSeTraduceASiMismo(t *testing.T) {
	for codigo, formas := range enclaro.Codigos {
		if codigo != "error" && (formas[0] == codigo || formas[1] == codigo) {
			t.Errorf("%q sale sin traducir: %q", codigo, formas)
		}
	}
}

// Un listado enseña el valor que se escribe y su nombre, para todos los roles.
func TestLosRolesLlevanValorYNombre(t *testing.T) {
	for _, r := range authz.Roles {
		if got, want := enclaro.Rol(string(r)), string(r)+" ["+r.Label()+"]"; got != want {
			t.Errorf("Rol(%q) = %q, quería %q", r, got, want)
		}
	}
	if got := enclaro.Rol("guardia"); got != "guardia" {
		t.Errorf("un rol propio sale como llegó: %q", got)
	}
}

// Los campos de una respuesta que traen códigos, y las excepciones: lo que con ese nombre no es un código.
var (
	camposConCodigo = map[string]bool{"State": true, "Status": true, "Role": true, "Verdict": true, "Outcome": true,
		"Result": true, "Decision": true, "Visibility": true, "StateReason": true, "Phase": true, "Review": true,
		"MaxRole": true, "MemberBaseRole": true}
	noSonCodigos = map[string]bool{
		"c.Status": true, // la frase de la cadena de propuestas
		"i.Status": true, // el número de HTTP de una entrega
	}
	// Lo que deja pasar el texto tal cual: a través de cualquier otra función se da por traducido.
	dejanPasar = map[string]bool{"linea": true, "inline": true, "oneLine": true, "clip": true, "orDash": true,
		"Sprintf": true, "Sprint": true, "Join": true, "TrimSpace": true, "ToLower": true, "partes": true,
		"dotted": true, "append": true}
)

func nombreDe(f ast.Expr) string {
	switch x := f.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

// crudos son los campos con código que llegan a e sin pasar por una traducción.
func crudos(e ast.Expr) []*ast.SelectorExpr {
	var out []*ast.SelectorExpr
	switch x := e.(type) {
	case *ast.SelectorExpr:
		if base, ok := x.X.(*ast.Ident); camposConCodigo[x.Sel.Name] && !(ok && noSonCodigos[base.Name+"."+x.Sel.Name]) {
			out = append(out, x)
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			out = append(crudos(x.X), crudos(x.Y)...)
		}
	case *ast.ParenExpr:
		out = crudos(x.X)
	case *ast.CallExpr:
		if dejanPasar[nombreDe(x.Fun)] {
			for _, a := range x.Args {
				out = append(out, crudos(a)...)
			}
		}
	}
	return out
}

// Ninguna línea de jh ni frase de MCP enseña un código sin traducir: lo que se pinta con p.di o t.line (y los motivos de
// una espera) pasa por enclaro o por su propio nombrador.
func TestLaSalidaParaPersonasNoEnsenaCodigos(t *testing.T) {
	for _, carpeta := range []string{"../terminal", "../mcpsrv"} {
		rutas, err := filepath.Glob(carpeta + "/*.go")
		if err != nil || len(rutas) == 0 {
			t.Fatalf("no hay fuentes en %s: %v", carpeta, err)
		}
		for _, ruta := range rutas {
			if strings.HasSuffix(ruta, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, ruta, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			revisa := func(es []ast.Expr) {
				for _, e := range es {
					for _, c := range crudos(e) {
						t.Errorf("%s: .%s se enseña sin traducir (internal/enclaro)", fset.Position(c.Pos()), c.Sel.Name)
					}
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CallExpr:
					if s, ok := x.Fun.(*ast.SelectorExpr); ok && (s.Sel.Name == "di" || s.Sel.Name == "line") {
						revisa(x.Args)
					}
				case *ast.AssignStmt:
					if s, ok := x.Lhs[0].(*ast.SelectorExpr); ok {
						switch s.Sel.Name {
						case "failed", "falta", "detail":
							revisa(x.Rhs)
						}
					}
				}
				return true
			})
		}
	}
}

// Los avisos de lo que sigues no salen con su código en jh ni en MCP.
func TestLosAvisosDeLoQueSiguesSeDicenEnEspanol(t *testing.T) {
	for _, clase := range []string{conv.NoticeFollowComment, conv.NoticeFollowVersion, conv.NoticeFollowMerged,
		conv.NoticeFollowClosed, conv.NoticeFollowApproved, conv.NoticeFollowChanges, "follow_discussion"} {
		if got := enclaro.Aviso(clase); got == clase {
			t.Errorf("%s sale tal cual", clase)
		}
	}
}
