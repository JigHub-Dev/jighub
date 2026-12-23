package contexto

import (
	"strings"
	"testing"
)

// El tamaño pedido vale también cuando lo que no cabe son los responsables que dice CODEOWNERS.
func TestLosResponsablesNoPasanElTope(t *testing.T) {
	long := strings.Repeat("a", 30000)
	for _, files := range [][]PackFile{
		{{Path: "a.go", Owners: []string{long}}},
		{{Path: "a.go", Owners: []string{long}}, {Path: "b.go", Owners: []string{long}}, {Path: "c.go"}},
	} {
		p := Pack{Terms: []string{}, Files: files}
		Fit(&p, MinBytes)
		if n := Size(&p); n > MinBytes || !p.Truncated || len(p.Files) == 0 {
			t.Errorf("%d bytes, %d archivos, recortado %v", n, len(p.Files), p.Truncated)
		}
	}
}
