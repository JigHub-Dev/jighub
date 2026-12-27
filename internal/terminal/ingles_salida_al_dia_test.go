package terminal

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// La pareja en inglés se busca por la frase en español entera: al cambiar solo la del código, jh en inglés vuelve a hablar
// en español sin que nada falle (le pasó a «jh entrar»). Toda frase escrita en español tiene que tener la suya al día.
func TestLasFrasesDeSalidaTienenSuInglés(t *testing.T) {
	español := regexp.MustCompile(`[áéíóúñ¿]|(?i)(^|\s)(el|la|los|las|que|para|con|del|una|por)(\s|$)`)
	verbo := regexp.MustCompile(`%[-+# 0-9.*]*[a-zA-Z]`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "di" && sel.Sel.Name != "tr" && sel.Sel.Name != "diSinJSON" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			es, err := strconv.Unquote(lit.Value)
			if _, has := salidaIngles[es]; err == nil && !has && español.MatchString(verbo.ReplaceAllString(es, "")) {
				t.Errorf("%s: sin inglés al día: %q", fset.Position(lit.Pos()), es)
			}
			return true
		})
	}
}
