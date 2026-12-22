package highlight

import (
	"slices"
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2/lexers"
)

// La memoria por extensión tiene que dar lo mismo que preguntar a chroma cada vez, también para los nombres especiales, sus
// copias con sufijo y las segundas vueltas.
func TestPorPatronEsIgualQueChroma(t *testing.T) {
	nombres := []string{
		"main.go", "otro.go", "x.go.bak", "a.test.ts", "b.test.ts", "notas.txt", "CMakeLists.txt", "meson_options.txt", "algo.conf",
		"nginx.conf", "apache.conf", "v.mod", "x.mod", "sin_punto", "bash_aliases", "mi.bash_profile", "a.tar.gz", "x.c", "x.h",
		"poetry.lock", "otro.lock", "Makefile.am", "Dockerfile.dev", "Caddyfile.prod", "config.yaml.in", "~", ".bak",
	}
	for _, l := range lexers.GlobalLexerRegistry.Lexers {
		c := l.Config()
		for _, glob := range slices.Concat(c.Filenames, c.AliasFilenames) {
			n := strings.NewReplacer("*", "x", "?", "s", "[", "", "]", "").Replace(glob)
			nombres = append(nombres, n, n+".bak", "z"+n)
		}
	}
	nombre := func(n string) string {
		if l := lexers.Match(n); l != nil {
			return l.Config().Name
		}
		return ""
	}
	quiero := map[string]string{}
	for _, n := range nombres {
		quiero[n] = nombre(n)
	}
	for vuelta := range 2 {
		for _, n := range nombres {
			got := ""
			if l := porPatron("dir/" + n); l != nil {
				got = l.Config().Name
			}
			if want := quiero[n]; got != want {
				t.Errorf("vuelta %d, %q: %q, chroma dice %q", vuelta, n, got, want)
			}
		}
		if t.Failed() {
			return
		}
	}
}
