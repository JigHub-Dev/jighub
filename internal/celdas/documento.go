package celdas

// Un markdown se compara además por bloques (párrafos, listas, títulos, código), para ver pintado lo que cambió: cada bloque es
// como una celda de texto de un cuaderno y se alinea igual. Las líneas siguen siendo la vista de entrada y donde se comenta.

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"jighub/internal/notebook"
)

const (
	maxBlocks   = 3000
	maxDefBytes = 16 << 10
)

// reDefinition es la definición de un enlace de referencia («[nombre]: dirección»): vale para todo el documento, así que
// acompaña a cada bloque que se pinta.
var reDefinition = regexp.MustCompile(`^ {0,3}\[[^\]^][^\]]*\]:\s+\S`)

// Documents compara dos markdown por bloques. nil es «no existe».
func Documents(ctx context.Context, before, after []byte) Result {
	res := Result{Kind: "documento"}
	read := func(data []byte) (*notebook.Notebook, string, bool) {
		parts, defs := blocks(string(data))
		if len(parts) > maxBlocks {
			return nil, "", false
		}
		nb := &notebook.Notebook{Total: len(parts)}
		for _, p := range parts {
			nb.Cells = append(nb.Cells, notebook.Cell{Type: "markdown", Source: p})
		}
		return nb, defs, true
	}
	old, oldDefs, okOld := read(before)
	cur, curDefs, okCur := read(after)
	if !okOld || !okCur {
		res.Why = "El documento tiene demasiados bloques para compararlo así: míralo por líneas."
		return res
	}
	compareNotebooks(ctx, &res, old, cur)
	if res.Notebook == nil {
		return res
	}
	for i := range res.Notebook.Cells {
		c := &res.Notebook.Cells[i]
		c.SrcBefore = paintSource(c.SrcBefore, oldDefs, c.A == 1)
		c.SrcAfter = paintSource(c.SrcAfter, curDefs, c.B == 1)
	}
	return res
}

// paintSource es lo que se pinta de un bloque: los datos de cabecera como el YAML que son y, al resto, sus definiciones.
func paintSource(block, defs string, first bool) string {
	if block == "" {
		return ""
	}
	if first && strings.HasPrefix(block, "---\n") {
		if body, ok := strings.CutSuffix(block, "\n---"); ok && !strings.Contains(body, "```") {
			return "```yaml\n" + strings.TrimPrefix(body, "---\n") + "\n```"
		}
	}
	if defs != "" {
		return block + "\n\n" + defs
	}
	return block
}

func fenceOf(trimmed string) string {
	for _, c := range []string{"`", "~"} {
		if strings.HasPrefix(trimmed, c+c+c) {
			return trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, c))]
		}
	}
	return ""
}

// blocks parte un markdown en sus bloques de primer nivel, sin partir un bloque de código ni separar de una lista lo que va
// sangrado. defs son las definiciones de enlaces.
func blocks(src string) (out []string, defs string) {
	src = strings.ReplaceAll(strings.TrimPrefix(src, "\uFEFF"), "\r\n", "\n")
	lines := strings.Split(src, "\n")
	var cur []string
	flush := func() {
		for len(cur) > 0 && strings.TrimSpace(cur[len(cur)-1]) == "" {
			cur = cur[:len(cur)-1]
		}
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, "\n"))
		}
		cur = nil
	}
	start := 0
	if len(lines) > 1 && lines[0] == "---" {
		for i := 1; i < len(lines); i++ {
			if lines[i] == "---" {
				out, start = append(out, strings.Join(lines[:i+1], "\n")), i+1
				break
			}
		}
	}
	// next es, por cada línea, la siguiente que no está en blanco: se calcula de atrás adelante para no buscarla cada vez.
	next := make([]int, len(lines)+1)
	next[len(lines)] = -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			next[i] = i
		} else {
			next[i] = next[i+1]
		}
	}
	var found strings.Builder
	fence := ""
	for i := start; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " \t")
		switch {
		case fence != "":
			cur = append(cur, line)
			if strings.HasPrefix(trimmed, fence) && strings.TrimSpace(strings.TrimLeft(trimmed, fence[:1])) == "" {
				fence = ""
			}
		case fenceOf(trimmed) != "":
			fence = fenceOf(trimmed)
			cur = append(cur, line)
		case trimmed == "":
			if j := next[i]; len(cur) > 0 && (j < 0 || lines[j][0] != ' ' && lines[j][0] != '\t') {
				flush()
			} else if len(cur) > 0 {
				cur = append(cur, line)
			}
		case strings.HasPrefix(line, "#"):
			flush()
			cur = []string{line}
			flush()
		default:
			if reDefinition.MatchString(line) && found.Len()+len(line) < maxDefBytes {
				found.WriteString(line + "\n")
			}
			cur = append(cur, line)
		}
	}
	flush()
	return out, strings.TrimSuffix(found.String(), "\n")
}

// Drawings compara un mapa o una pieza por su dibujo: cada lado es un solo bloque con el archivo entero entre vallas, que la web
// pinta con md.Figure. Un archivo que pasa del tope de un bloque se queda en sus líneas.
func Drawings(ctx context.Context, lang string, before, after []byte) Result {
	res := Result{Kind: "documento"}
	if !utf8.Valid(before) || !utf8.Valid(after) {
		res.Why = "El archivo no es de texto: aquí no se puede dibujar."
		return res
	}
	read := func(data []byte) *notebook.Notebook {
		nb := &notebook.Notebook{}
		if data != nil {
			nb.Total = 1
			nb.Cells = []notebook.Cell{{Type: "markdown", Source: "```" + lang + "\n" + strings.TrimSuffix(string(data), "\n") + "\n```"}}
		}
		return nb
	}
	compareNotebooks(ctx, &res, read(before), read(after))
	return res
}
