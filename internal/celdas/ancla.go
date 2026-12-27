package celdas

// Dónde empieza una celda o una fila en el archivo, para anclar un comentario a su línea (docs/diseno/CAMBIOS-POR-CELDAS.md).

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"path"
	"strings"

	"jighub/internal/notebook"
	"jighub/internal/tabular"
)

// Lo que puede pesar cada versión de un archivo para compararlo o comentarlo por celdas.
const (
	MaxNotebookBytes = 8 << 20
	MaxTableBytes    = 1 << 20
)

// Noun es «celda» en un cuaderno, «fila» en una tabla CSV o TSV y "" en lo demás, por la extensión.
func Noun(file string) string {
	switch strings.ToLower(path.Ext(file)) {
	case ".csv", ".tsv":
		return "fila"
	case ".ipynb":
		return "celda"
	}
	return ""
}

// Limit es lo que puede pesar el archivo file.
func Limit(file string) int64 {
	if Noun(file) == "celda" {
		return MaxNotebookBytes
	}
	return MaxTableBytes
}

// Locate dice en qué línea del archivo (desde 1) empieza la celda o la fila n (desde 1, como las numera la comparación; en una
// tabla sin contar el encabezado) y con qué texto, que es texto plano sin recortar.
func Locate(file string, data []byte, n int) (line int, text string, ok bool) {
	if n < 1 || int64(len(data)) > Limit(file) {
		return 0, "", false
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	switch Noun(file) {
	case "celda":
		return locateCell(data, n)
	case "fila":
		var sep rune
		if strings.EqualFold(path.Ext(file), ".tsv") {
			sep = '\t'
		}
		return locateRow(data, sep, n)
	}
	return 0, "", false
}

func locateRow(data []byte, sep rune, n int) (int, string, bool) {
	t, err := tabular.Parse(data, sep)
	if err != nil || n > len(t.Rows) {
		return 0, "", false
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.ReuseRecord = t.Sep, t.Lenient, -1, true
	for range n + 1 { // el encabezado y las n filas
		if _, err := r.Read(); err != nil {
			return 0, "", false
		}
	}
	line, _ := r.FieldPos(0)
	return line, strings.ReplaceAll(strings.Join(t.Rows[n-1], " | "), "\n", " "), true
}

func locateCell(data []byte, n int) (int, string, bool) {
	nb, err := notebook.Parse(data)
	if err != nil || n > len(nb.Cells) {
		return 0, "", false
	}
	text := "(celda vacía)" // idioma: no
	for l := range strings.SplitSeq(nb.Cells[n-1].Source, "\n") {
		if strings.TrimSpace(l) != "" {
			text = l
			break
		}
	}
	// El parser no dice dónde está cada celda: se recorre el JSON hasta la n-ésima de «cells».
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return 0, "", false
	}
	var skip json.RawMessage
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return 0, "", false
		}
		if key != "cells" {
			if dec.Decode(&skip) != nil {
				return 0, "", false
			}
			continue
		}
		if _, err := dec.Token(); err != nil {
			return 0, "", false
		}
		for i := 1; dec.More(); i++ {
			at := int(dec.InputOffset())
			if i == n {
				for at < len(data) && strings.IndexByte(", \t\r\n", data[at]) >= 0 {
					at++
				}
				return 1 + bytes.Count(data[:at], []byte("\n")), text, true
			}
			if dec.Decode(&skip) != nil {
				return 0, "", false
			}
		}
		break
	}
	return 0, "", false
}
