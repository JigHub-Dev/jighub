package highlight

import (
	"fmt"
	"strings"
	"testing"
)

// Nombres largos o sin fin de extensiones distintas no llenan la memoria de lexers.
func TestLexerMemoryIsCapped(t *testing.T) {
	long := strings.Repeat("z", 8<<10)
	porPatron("dir/a." + long)
	if _, ok := recordados.Load("*." + long); ok {
		t.Fatal("se recordó un nombre de 8 KiB")
	}
	for i := range maxRecordados + 50 {
		porPatron(fmt.Sprintf("dir/a.ext%d", i))
	}
	n := 0
	recordados.Range(func(k, _ any) bool {
		if len(k.(string)) > maxNombreRecordado {
			t.Errorf("clave de %d bytes", len(k.(string)))
		}
		n++
		return true
	})
	if n > maxRecordados {
		t.Fatalf("claves: %d, tope %d", n, maxRecordados)
	}
	porPatron("dir/a.nueva")
	if _, ok := recordados.Load("*.nueva"); !ok {
		t.Error("llena, ya no recuerda lo nuevo")
	}
}
