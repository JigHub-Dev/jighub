package celdas

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func TestBlocks(t *testing.T) {
	src := "---\nt: 1\n---\n# Uno\ntexto\nsigue\n\n- a\n\n  dentro de a\n- b\n\n```go\n\n# no es título\n```\n## Dos\n[ref]: https://example.com\n\nfin\n"
	got, defs := blocks(src)
	want := []string{"---\nt: 1\n---", "# Uno", "texto\nsigue", "- a\n\n  dentro de a\n- b", "```go\n\n# no es título\n```", "## Dos",
		"[ref]: https://example.com", "fin"}
	if !slices.Equal(got, want) || defs != "[ref]: https://example.com" {
		t.Errorf("bloques: %q %q", got, defs)
	}
	if got, _ := blocks(""); len(got) != 0 {
		t.Errorf("vacío: %q", got)
	}
}

func TestDocuments(t *testing.T) {
	res := Documents(context.Background(), []byte("---\na: 1\n---\n# T\n\nigual\n\nviejo [x][r]\n\n[r]: /a\n"),
		[]byte("---\na: 2\n---\n# T\n\nigual\n\nnuevo [x][r]\n\n[r]: /a\n"))
	if res.Kind != "documento" || res.Notebook == nil || res.Notebook.Changed != 2 {
		t.Fatalf("comparación: %+v", res)
	}
	cells := res.Notebook.Cells
	if !strings.HasPrefix(cells[0].SrcAfter, "```yaml\na: 2") {
		t.Errorf("cabecera: %q", cells[0].SrcAfter)
	}
	var painted string
	for _, c := range cells {
		if strings.HasPrefix(c.SrcAfter, "nuevo") {
			painted = c.SrcAfter
		}
	}
	if painted != "nuevo [x][r]\n\n[r]: /a" {
		t.Errorf("el bloque se pinta con sus definiciones: %q", painted)
	}
	if text := res.Text(); !strings.Contains(text, "Bloques: ") || strings.Contains(text, "Celda") {
		t.Errorf("texto: %s", text)
	}
}
