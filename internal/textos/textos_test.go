package textos

import (
	"go/scanner"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/idioma"
)

func TestTodoEstaEnLosDosIdiomas(t *testing.T) {
	for _, f := range idioma.Fallos() {
		t.Error(f)
	}
}

// En las islas y el JS de la web los textos se escriben donde se usan, con sus dos versiones: tx('Copy', 'Copiar') y
// txn(n, ['%s file', '%s files'], ['%s archivo', '%s archivos']).
var (
	cadena  = "(?:'(?:\\\\.|[^'\\\\\n])+'|\"(?:\\\\.|[^\"\\\\\n])+\"|`(?:\\\\.|[^`\\\\])+`)"
	llamada = regexp.MustCompile(`\btxn?\(`)
	bienTx  = regexp.MustCompile(`^tx\(\s*` + cadena + `\s*,\s*` + cadena + `\s*,?\s*\)`)
	par     = `\[\s*` + cadena + `\s*,\s*` + cadena + `\s*,?\s*\]`
	bienTxn = regexp.MustCompile(`^txn\(\s*[^,\[]+,\s*` + par + `\s*,\s*` + par + `\s*,?\s*\)`)
)

func TestElJSLlevaLosDosIdiomas(t *testing.T) {
	raiz := os.DirFS("../../web/src")
	err := fs.WalkDir(raiz, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !(strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".jsx")) || path == "js/idioma.js" || strings.HasSuffix(path, ".test.js") {
			return err
		}
		b, err := fs.ReadFile(raiz, path)
		if err != nil {
			return err
		}
		src := string(b)
		for _, m := range llamada.FindAllStringIndex(src, -1) {
			resto := src[m[0]:]
			if !bienTx.MatchString(resto) && !bienTxn.MatchString(resto) {
				t.Errorf("web/src/%s:%d: tx y txn llevan el inglés y el español escritos ahí", path, 1+strings.Count(src[:m[0]], "\n"))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// En templ, «@componente() { x }» pasa x como contenido del componente, y ahí una expresión suelta no se evalúa: la página
// enseña el código. El texto va en su propia línea, después de la llamada. Lo mismo con un atributo sin llaves (label=textos.X).
func TestNingunTextoSePintaComoCodigo(t *testing.T) {
	malo := regexp.MustCompile(`@[\w.]+\((?:[^()]|\((?:[^()]|\([^()]*\))*\))*\)[ \t]*\{[ \t]*(textos|idioma)\.|[\w-]+=(textos|idioma)\.`)
	err := filepath.WalkDir("..", func(ruta string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(ruta, ".templ") {
			return err
		}
		b, err := os.ReadFile(ruta)
		for _, m := range malo.FindAll(b, -1) {
			t.Errorf("%s: %s … pinta el código, no el texto", ruta, m)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// El marcador «// idioma:» es un comentario de Go: dentro de un literal con acentos graves es parte del texto, y en una
// consulta SQL la rompe.
func TestNingunMarcadorDentroDeUnLiteral(t *testing.T) {
	err := filepath.WalkDir("..", func(ruta string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(ruta, ".go") || strings.HasSuffix(ruta, "_test.go") {
			return err
		}
		b, err := os.ReadFile(ruta)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		var sc scanner.Scanner
		sc.Init(fset.AddFile(ruta, fset.Base(), len(b)), b, nil, 0)
		for {
			pos, tok, lit := sc.Scan()
			if tok == token.EOF {
				return nil
			}
			if tok == token.STRING && strings.HasPrefix(lit, "`") && strings.Contains(lit, "// idioma:") {
				t.Errorf("%s: el marcador está dentro del literal", fset.Position(pos))
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}
