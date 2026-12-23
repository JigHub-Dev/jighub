package lenguajes

import (
	"strings"
	"testing"
)

// Entre todas las reglas hay un tope de bytes de patrón: cada archivo del árbol se compara con cada una.
func TestAtributosTopeDePatrones(t *testing.T) {
	line := strings.Repeat("*a", maxPatron/2) + " linguist-vendored\n"
	a := LeerAtributos([]byte(strings.Repeat(line, 100)))
	if len(a.reglas) != maxPatrones/maxPatron || len(a.Avisos) != 1 {
		t.Fatalf("%d reglas y %d avisos", len(a.reglas), len(a.Avisos))
	}
}

func FuzzAtributos(f *testing.F) {
	f.Add("*.pb.go linguist-generated\ndocs/** -linguist-documentation\n", "docs/a.pb.go")
	f.Add("/ linguist-language=\n** linguist-detectable=false\n!x linguist-vendored\n", "/")
	f.Add("\"a b\" linguist-vendored\n x/ linguist-generated # y\n", "")
	f.Fuzz(func(t *testing.T, src, ruta string) {
		a := LeerAtributos([]byte(src))
		a.Clasificar(ruta, ruta, 1)
		if len(a.reglas) > maxReglas || len(a.Avisos) > maxAvisos {
			t.Fatalf("%d reglas y %d avisos", len(a.reglas), len(a.Avisos))
		}
	})
}
