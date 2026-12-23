package web

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/web/vistas/vcodigo"
)

// Ataque: un JSON de unas decenas de KiB muy anidado pedía gigabytes al sangrarlo.
func TestBuildJSONAttackDeep(t *testing.T) {
	data := []byte(strings.Repeat("[", 9000) + strings.Repeat("1,", 200_000) + "1" + strings.Repeat("]", 9000))
	start := time.Now()
	if _, err := buildJSON(context.Background(), "a.json", data); err == nil {
		t.Fatal("debía rechazar la vista formateada")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("tardó %s", d)
	}
}

// Ataque: miles de referencias a una imagen pegada multiplicaban su tamaño hasta agotar la memoria.
func TestNotebookAttackRepeatedAttachment(t *testing.T) {
	uri := "data:image/png;base64," + strings.Repeat("A", 1<<20)
	nb := &notebook.Notebook{Cells: []notebook.Cell{{
		Type: "markdown", Source: strings.Repeat("![a](attachment:a.png)\n\n", 3000), Attachments: map[string]string{"a.png": uri},
	}, {
		Type: "markdown", Source: "![a](attachment:a.png)", Attachments: map[string]string{"a.png": uri},
	}}}
	out := vcodigo.BuildNotebook(context.Background(), nb, md.Options{})
	if len(out.Cells[0].HTML) > 1<<20 || out.Notice == "" {
		t.Fatalf("la celda repetida no debía expandirse: %d bytes, aviso %q", len(out.Cells[0].HTML), out.Notice)
	}
	if !strings.Contains(out.Cells[1].HTML, `src="data:image/png;base64,`) {
		t.Fatal("una imagen normal debía ponerse")
	}
}

// Ataque: cada celda cabe por separado, pero entre todas no: la suma de lo que sale tiene tope.
func TestNotebookAttackTotalOutput(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	nb := &notebook.Notebook{Total: 400}
	for range 400 {
		nb.Cells = append(nb.Cells, notebook.Cell{Type: "raw", Source: big, Outputs: []notebook.Output{{Kind: notebook.OutText, Text: big}}})
	}
	out := vcodigo.BuildNotebook(context.Background(), nb, md.Options{})
	total := 0
	for _, c := range out.Cells {
		total += len(c.Raw) + len(c.HTML) + len(c.Lines)
		for _, o := range c.Outputs {
			total += len(o.Text) + len(o.Src)
		}
	}
	if total > vcodigo.MaxNotebookHTML || len(out.Cells) == 0 || len(out.Cells) >= 400 || !strings.Contains(out.Notice, "demasiado grande") {
		t.Fatalf("sin tope total: %d bytes en %d celdas, aviso %q", total, len(out.Cells), out.Notice)
	}

	// Una sola celda hecha de saltos de línea: se corta antes de partirla.
	lines := &notebook.Notebook{Total: 1, Cells: []notebook.Cell{{Type: "code", Source: strings.Repeat("\n", 4<<20)}}}
	if out := vcodigo.BuildNotebook(context.Background(), lines, md.Options{}); len(out.Cells) != 0 || !strings.Contains(out.Notice, "demasiado grande") {
		t.Fatalf("la celda de líneas no debía pintarse: %d celdas, aviso %q", len(out.Cells), out.Notice)
	}
}

// Ataque: un archivo de un millón de líneas no puede pedir un millón de filas de HTML.
func TestLineCut(t *testing.T) {
	data := []byte(strings.Repeat("\n", 1<<20))
	if got := lineCut(data, maxViewLines+1); got != maxViewLines+1 {
		t.Fatalf("corte en %d", got)
	}
	if got := lineCut([]byte("a\nb"), maxViewLines); got != 3 {
		t.Fatalf("archivo corto: %d", got)
	}
}
