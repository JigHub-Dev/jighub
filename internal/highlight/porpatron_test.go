package highlight

import (
	"bufio"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// La tabla tiene que elegir el mismo lenguaje que lexers.Match: con cada patrón de chroma, sus copias con sufijo y nombres raros.
// NOMBRES admite además archivos con rutas reales, separados por comas.
func TestMatchEsIgualQueChroma(t *testing.T) {
	nombres := []string{
		"", ".", "..", "/", "a/", "~", ".bak", ".in", "a~", "a..go", "a.go.", "..go", ".go", "go", "a b.py", "é.py", "ñ.Ñ", "日本.rs",
		"a\xff.c", "main.GO", "X.C", "x.C", "MAKEFILE", "makefile", "sin_punto", "a.tar.gz", "x.h", "x.v", "x.m", "x.pl", "x.ts",
		"x.go.bak.old", "x.go~~", "x.in.in", "go.mod", "CMakeLists.txt", "notas.txt", "bash_x", ".bash_x", ".env.local", "a.1",
		"a.phps", "a.php5", "a.xbm", "a.sed", "Dockerfile.", "Makefile.am", "[a].c", "*.c", "a?.go", `a\b.go`,
		strings.Repeat("a.", 300) + "go", strings.Repeat(".", 500), strings.Repeat("z", 5000) + ".py.orig",
	}
	// De cada patrón salen un nombre que lo cumple y sus variaciones.
	expandir := strings.NewReplacer("*", "x", "?", "s", "[1-9]", "3", "[345]", "4", "[gs]", "g", "[bp]", "p", "[", "", "]", "")
	for _, l := range lexers.GlobalLexerRegistry.Lexers {
		c := l.Config()
		for _, glob := range slices.Concat(c.Filenames, c.AliasFilenames) {
			n := expandir.Replace(glob)
			nombres = append(nombres, n, "z"+n, n+"z", "."+n, "a."+n, strings.ToUpper(n), strings.ToLower(n),
				strings.ReplaceAll(glob, "*", ""), strings.ReplaceAll(glob, "*", ".."), glob)
			for _, suf := range sufijosIgnorados {
				nombres = append(nombres, n+suf, n+suf+suf, n+suf+".bak")
			}
		}
	}
	for _, lista := range strings.FieldsFunc(os.Getenv("NOMBRES"), func(r rune) bool { return r == ',' }) {
		f, err := os.Open(lista)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for sc := bufio.NewScanner(f); sc.Scan(); {
			nombres = append(nombres, path.Base(sc.Text()))
		}
	}
	nombre := func(l chroma.Lexer) string {
		if l == nil {
			return "nada"
		}
		return l.Config().Name
	}
	slices.Sort(nombres)
	nombres = slices.Compact(nombres)
	diferencias := 0
	for _, n := range nombres {
		// Se compara el lexer mismo, no su nombre.
		if got, want := Match(n), lexers.Match(n); got != want {
			if diferencias++; diferencias <= 20 {
				t.Errorf("%.80q: %s, chroma dice %s", n, nombre(got), nombre(want))
			}
		}
		enMinusculas := ""
		if l := Match(n); l != nil {
			enMinusculas = strings.ToLower(l.Config().Name)
		}
		if got := MatchName(n); got != enMinusculas {
			t.Fatalf("%.80q: MatchName %q, Match %q", n, got, enMinusculas)
		}
	}
	t.Logf("%d nombres distintos, %d diferencias", len(nombres), diferencias)
}

// Filtrar por lenguaje pregunta por cada ruta del árbol: el caso normal no reserva memoria.
func TestMatchNameNoReservaMemoria(t *testing.T) {
	nombres := []string{"d/x.c", "d/x.h", "d/x.go~", "d/Makefile", "d/bash_x", "d/x.1", "d/a.b.desconocida", "d/sin_punto"}
	MatchName(nombres[0])
	for _, n := range nombres {
		if a := testing.AllocsPerRun(20, func() { MatchName(n) }); a != 0 {
			t.Errorf("%q: %v asignaciones", n, a)
		}
	}
}
