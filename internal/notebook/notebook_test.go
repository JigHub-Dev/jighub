package notebook

import (
	"encoding/base64"
	"runtime"
	"strings"
	"testing"
)

// png1 es un PNG de 1x1 válido.
const png1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func TestParseEmptyNotebook(t *testing.T) {
	nb, err := Parse([]byte(`{"cells": [], "metadata": {}, "nbformat": 4, "nbformat_minor": 5}`))
	if err != nil || len(nb.Cells) != 0 || nb.Version != "4.5" {
		t.Fatalf("vacío: %v %+v", err, nb)
	}
}

func TestParseErrors(t *testing.T) {
	for name, in := range map[string]string{
		"no es json":  `no`,
		"sin formato": `{"cells": []}`,
		"v3":          `{"nbformat": 3, "worksheets": []}`,
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s: debía fallar", name)
		}
	}
}

func TestParseCellsAndOutputs(t *testing.T) {
	in := `{"nbformat": 4, "nbformat_minor": 2,
	"metadata": {"kernelspec": {"name": "python3", "language": "python"}, "language_info": {"name": "Python"}},
	"cells": [
	 {"cell_type": "markdown", "source": ["# Título\n", "texto"]},
	 {"cell_type": "code", "execution_count": 3, "source": "print(1)", "outputs": [
	   {"output_type": "stream", "name": "stdout", "text": ["1\n"]},
	   {"output_type": "execute_result", "execution_count": 3, "data": {"text/plain": "42", "text/html": "<b>42</b>"}},
	   {"output_type": "display_data", "data": {"image/png": "` + png1 + `", "text/plain": "<Figure>"}},
	   {"output_type": "display_data", "data": {"text/html": "<script>alert(1)</script>"}},
	   {"output_type": "error", "ename": "ValueError", "evalue": "\u001b[31mmal\u001b[0m", "traceback": ["\u001b[0;31m---\u001b[0m", "ValueError: mal"]}
	 ]},
	 {"cell_type": "raw", "source": "x"}
	]}`
	nb, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if nb.Lang != "python" || len(nb.Cells) != 3 {
		t.Fatalf("lang=%q celdas=%d", nb.Lang, len(nb.Cells))
	}
	if nb.Cells[0].Source != "# Título\ntexto" {
		t.Errorf("source en lista: %q", nb.Cells[0].Source)
	}
	c := nb.Cells[1]
	if c.Exec != 3 || len(c.Outputs) != 5 {
		t.Fatalf("exec=%d salidas=%d", c.Exec, len(c.Outputs))
	}
	if o := c.Outputs[0]; o.Kind != OutText || o.Text != "1\n" || o.Stream != "stdout" {
		t.Errorf("stream: %+v", o)
	}
	if o := c.Outputs[1]; o.Kind != OutText || o.Text != "42" || o.Exec != 3 || !strings.Contains(o.Note, "HTML") {
		t.Errorf("resultado: %+v", o)
	}
	if o := c.Outputs[2]; o.Kind != OutImage || o.Mime != "image/png" || !strings.HasPrefix(o.DataURI(), "data:image/png;base64,") {
		t.Errorf("imagen: %+v", o)
	}
	if o := c.Outputs[3]; o.Kind != OutHTML || o.Text != "" {
		t.Errorf("html no se muestra: %+v", o)
	}
	if o := c.Outputs[4]; o.Kind != OutError || o.Name != "ValueError" || o.Value != "mal" || strings.Contains(o.Text, "\x1b") || !strings.Contains(o.Text, "ValueError: mal") {
		t.Errorf("error: %+v", o)
	}
}

func TestImagesAreValidated(t *testing.T) {
	notPNG := base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>"))
	in := `{"nbformat": 4, "cells": [{"cell_type": "code", "source": "", "outputs": [
	 {"output_type": "display_data", "data": {"image/png": "` + notPNG + `"}},
	 {"output_type": "display_data", "data": {"image/png": "%%%no es base64"}}
	]}]}`
	nb, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range nb.Cells[0].Outputs {
		if o.Kind != OutOmit || o.B64 != "" {
			t.Errorf("imagen %d: debía omitirse: %+v", i, o)
		}
	}
}

func TestLongOutputIsClipped(t *testing.T) {
	long := strings.Repeat("é", MaxText) // 2 bytes por carácter
	in := `{"nbformat": 4, "cells": [{"cell_type": "code", "source": "", "outputs": [{"output_type": "stream", "name": "stdout", "text": "` + long + `"}]}]}`
	nb, err := Parse([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	o := nb.Cells[0].Outputs[0]
	if !o.Truncated || len(o.Text) > MaxText || !strings.Contains(o.Note, "200 KB") {
		t.Errorf("recorte: truncated=%v len=%d nota=%q", o.Truncated, len(o.Text), o.Note)
	}
	if strings.ContainsRune(o.Text, '\uFFFD') {
		t.Error("el recorte partió un carácter")
	}
}

func TestStripANSI(t *testing.T) {
	got := StripANSI("\x1b[1;31mrojo\x1b[0m y \x1b]0;título\x07normal")
	if got != "rojo y normal" {
		t.Errorf("ansi: %q", got)
	}
}

// Ataque: millones de elementos vacíos no se materializan; salen contados.
func TestAttackManyEmptyElements(t *testing.T) {
	empty := func(n int) string { return strings.TrimSuffix(strings.Repeat("{},", n), ",") }
	in := `{"nbformat": 4, "cells": [{"cell_type": "code", "source": ["a", "b"], "outputs": [` +
		strings.TrimSuffix(strings.Repeat(`{"output_type":"stream","text":"x"},`, MaxOutputs+7), ",") + `]},` + empty(200_000) + `]}`
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	nb, err := Parse([]byte(in))
	runtime.ReadMemStats(&after)
	if err != nil || len(nb.Cells) != MaxCells || nb.Total != 200_001 {
		t.Fatalf("celdas: %v %d %d", err, len(nb.Cells), nb.Total)
	}
	if c := nb.Cells[0]; len(c.Outputs) != MaxOutputs || c.MoreOutputs != 7 || c.Source != "ab" {
		t.Fatalf("salidas: %d y %d más, fuente %q", len(c.Outputs), c.MoreOutputs, c.Source)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("reservó %d MiB para %d KiB de entrada", got>>20, len(in)>>10)
	}
}

func TestErrorPartsAreClipped(t *testing.T) {
	long := strings.Repeat("e", MaxText+10)
	nb, err := Parse([]byte(`{"nbformat": 4, "cells": [{"cell_type": "code", "source": "", "outputs": [
	 {"output_type": "error", "ename": "` + long + `", "evalue": "` + long + `", "traceback": ["uno", "dos"]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	o := nb.Cells[0].Outputs[0]
	if len(o.Name) != MaxText || len(o.Value) != MaxText || o.Text != "uno\ndos" || !o.Truncated || o.Note == "" {
		t.Fatalf("error sin recortar: nombre %d, mensaje %d, texto %q, nota %q", len(o.Name), len(o.Value), o.Text, o.Note)
	}
}

func TestCellLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"nbformat": 4, "cells": [`)
	for i := 0; i < MaxCells+5; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"cell_type": "markdown", "source": "x"}`)
	}
	b.WriteString(`]}`)
	nb, err := Parse([]byte(b.String()))
	if err != nil || len(nb.Cells) != MaxCells || nb.Total != MaxCells+5 {
		t.Fatalf("tope de celdas: %v %d %d", err, len(nb.Cells), nb.Total)
	}
}

// Salidas ricas: el SVG como imagen, markdown y fórmulas para pintar, JSON con sangría; y un objeto en `data` (los widgets) ya no
// hace que el cuaderno entero se lea como JSON inválido.
func TestRichOutputs(t *testing.T) {
	nb, err := Parse([]byte(`{"nbformat": 4, "metadata": {}, "cells": [{"cell_type": "code", "source": "", "outputs": [
		{"output_type": "display_data", "data": {"image/svg+xml": ["<?xml version=\"1.0\"?>\n", "<svg/>"], "text/plain": "<Figure>"}},
		{"output_type": "display_data", "data": {"text/markdown": "**x**", "text/plain": "<IPython.core.display.Markdown object>"}},
		{"output_type": "display_data", "data": {"text/latex": "\\frac{1}{2}"}},
		{"output_type": "display_data", "data": {"application/json": {"a": [1, 2]}}},
		{"output_type": "display_data", "data": {"application/vnd.jupyter.widget-view+json": {"model_id": "x"}, "text/plain": "100%"}},
		{"output_type": "display_data", "data": {"application/json": [{"b": 1}]}}
	]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	o := nb.Cells[0].Outputs
	if len(o) != 6 {
		t.Fatalf("salidas: %+v", o)
	}
	if o[0].Kind != OutImage || o[0].Mime != "image/svg+xml" {
		t.Errorf("svg: %+v", o[0])
	}
	if o[1].Rich != "markdown" || o[1].Text != "**x**" {
		t.Errorf("markdown: %+v", o[1])
	}
	if o[2].Rich != "markdown" || o[2].Text != "$$\n\\frac{1}{2}\n$$" {
		t.Errorf("fórmula: %+v", o[2])
	}
	if o[3].Text != "{\n  \"a\": [\n    1,\n    2\n  ]\n}" || o[4].Text != "100%" || o[5].Kind != OutText || o[5].Rich != "" {
		t.Errorf("json y widgets: %+v", o[3:])
	}
}
