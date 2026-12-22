package jigdops

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Lee todo el Go de cmd e internal, pruebas incluidas, y no depende de tener jigd. Falla si alguien nombra al llamar una
// operación que no es del servidor, o si abre por su cuenta un socket Unix en vez de pasar por el cliente. Los nombres que se
// arman al vuelo no se ven aquí: los cierran el cliente, que solo envía lo registrado y permitido (internal/jigd,
// TestOperacionesDelServidor), y el servidor de las pruebas (internal/jigdtest).
func TestCodeOnlyAsksTheServerForItsOperations(t *testing.T) {
	// Call y Request son las puertas del cliente y del servidor de pruebas. `call` es la interna del cliente y solo cuenta dentro
	// de internal/jigd: en otros paquetes ese nombre llama a otras cosas (herramientas MCP).
	doors := map[string]bool{"Call": true, "Request": true}
	opName := regexp.MustCompile(`^[a-z][a-z_]*$`)
	// Quien tiene por qué abrir un socket Unix: el cliente, los servidores de prueba y sus dobles, y el ejecutor de git.
	dialers := []string{"internal/jigd/", "internal/jigdtest/", "internal/codesearch/fakejigd/", "internal/gitsandbox/"}
	root := filepath.Join("..", "..")
	calls := 0
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_templ.go") {
				return err
			}
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var name string
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				args := literals(call.Args)
				if (name == "Dial" || name == "DialContext" || name == "DialTimeout") && slices.Contains(args, "unix") &&
					!strings.HasSuffix(rel, "_test.go") && !slices.ContainsFunc(dialers, func(p string) bool { return strings.HasPrefix(rel, p) }) {
					t.Errorf("%s: abre un socket Unix sin pasar por el cliente de jigd", set.Position(call.Pos()))
				}
				if !doors[name] && !(name == "call" && strings.HasPrefix(rel, "internal/jigd/")) || len(args) == 0 {
					return true
				}
				// El nombre va primero, o segundo detrás de un contexto.
				for _, op := range args[:min(2, len(args))] {
					if op == "" {
						continue
					}
					if opName.MatchString(op) {
						calls++
						if !Allowed(op) && !refusedOnPurpose[rel+" "+op] {
							t.Errorf("%s: «%s» no es una operación del servidor", set.Position(call.Pos()), op)
						}
					}
					break
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls < 100 {
		t.Fatalf("solo se vieron %d llamadas con nombre: la lectura del código dejó de encontrarlas", calls)
	}
}

// refusedOnPurpose son las pruebas que piden una operación ajena para comprobar que se niega.
var refusedOnPurpose = map[string]bool{
	"internal/jigd/client_test.go start":       true,
	"internal/jigdtest/jigdtest_test.go start": true,
}

// literals da cada argumento de texto literal en su sitio; lo que no lo es queda vacío.
func literals(args []ast.Expr) []string {
	out := make([]string, len(args))
	for i, a := range args {
		if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			out[i], _ = strconv.Unquote(lit.Value)
		}
	}
	return out
}
