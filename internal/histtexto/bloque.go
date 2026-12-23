package histtexto

// Buscar varias líneas seguidas (docs/diseno/QUIEN-PUSO-UN-TEXTO.md). Un diff solo enseña tres líneas de contexto, así que un
// bloque largo no se puede contar en él: se leen las dos versiones del archivo y se cuenta en cada una, como `git log -S`. Solo
// se leen los archivos cuyo diff nombra alguna línea del bloque.

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/histlineas"
	"jighub/internal/jigd"
)

const (
	// MaxBlockBytes y MaxBlockLines son lo más que mide un texto de varias líneas.
	MaxBlockBytes = 2000
	MaxBlockLines = 40
)

// normalize deja los saltos de línea en "\n" y quita los del final: un bloque pegado suele traer uno.
func normalize(text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	return strings.TrimRight(text, "\n")
}

// MultiLine dice si text se busca como un bloque de varias líneas.
func MultiLine(text string) bool { return strings.Contains(normalize(text), "\n") }

// checkBlock dice si un bloque se puede buscar: alguna de sus líneas tiene que decir algo, porque con ella se escogen los
// archivos que se leen.
func checkBlock(text string) error {
	if len(text) > MaxBlockBytes || strings.Count(text, "\n") >= MaxBlockLines || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || len(keys(text)) == 0 {
		return ErrText
	}
	return nil
}

// keys son las líneas del bloque que dicen bastante como para reconocer un diff que lo toca.
func keys(text string) (out []string) {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); utf8.RuneCountInString(l) >= MinRunes {
			out = append(out, l)
		}
	}
	return out
}

// names dice si el diff enseña alguna de las líneas: quien rompe o crea el bloque cambia algo entre su primera línea y su
// última, y el contexto de ese cambio son líneas del bloque.
func names(diff string, lines []string) bool {
	for _, l := range lines {
		if strings.Contains(diff, l) {
			return true
		}
	}
	return false
}

// version es un archivo de texto en un @N, con las claves tapadas; "" si no existe allí. ok es false si no se puede leer.
func version(ctx context.Context, src Source, project string, tx uint64, path string) (string, bool, error) {
	if tx == 0 { // para jig 0 es la punta
		return "", true, nil
	}
	data, info, err := src.ReadFile(ctx, project, tx, path, histlineas.MaxFile)
	var big *jigd.ContentTooLarge
	switch {
	case jigd.IsNotFound(err):
		return "", true, nil
	case errors.As(err, &big), jigd.IsUnsupportedFile(err):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	if info.Target != "" || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", false, nil
	}
	text := string(data)
	masked, ok := claves.RedactFile(text)
	if !ok {
		return "", false, nil
	}
	return strings.ReplaceAll(masked, "\r\n", "\n"), true, nil
}

// countBlock cuenta el bloque en el archivo antes y después del cambio. ok es false si no se pudo leer.
func countBlock(ctx context.Context, src Source, project string, tx uint64, f jigd.FileDiff, q Query) (File, bool, error) {
	var out File
	if !names(f.Diff, keys(q.Text)) {
		return out, true, nil
	}
	old, now := "", ""
	if f.Op != "add" {
		path := f.Path
		if f.Op == "rename" && f.OldPath != "" {
			path = f.OldPath
		}
		text, ok, err := version(ctx, src, project, tx-1, path)
		if err != nil || !ok {
			return out, ok, err
		}
		old = text
	}
	if f.Op != "delete" {
		text, ok, err := version(ctx, src, project, tx, f.Path)
		if err != nil || !ok {
			return out, ok, err
		}
		now = text
	}
	before, after := strings.Count(old, q.Text), strings.Count(now, q.Text)
	if before == after {
		return out, true, nil
	}
	kind, text := byte('+'), now
	if after > before {
		out.Added = after - before
	} else {
		out.Removed, kind, text = before-after, '-', old
	}
	out.Lines, out.MoreLines = blockLines(text, q.Text, kind, changedLines(f.Diff, kind))
	return out, true, nil
}

// changedLines son los números de las líneas que el diff puso ('+', del lado nuevo) o quitó ('-', del viejo).
func changedLines(diff string, kind byte) map[int]bool {
	out := map[int]bool{}
	rows, ok := histlineas.MaskedRows(diff)
	if !ok {
		return out
	}
	for _, r := range rows {
		switch {
		case r.Kind != kind:
		case kind == '+':
			out[r.New] = true
		default:
			out[r.Old] = true
		}
	}
	return out
}

// blockLines son las primeras líneas de una aparición del bloque en text: la que pisa algo de lo cambiado o, si ninguna, la primera.
func blockLines(text, block string, kind byte, changed map[int]bool) (out []Line, more int) {
	parts := strings.Split(block, "\n")
	chosen, line := -1, 0
	first, firstLine := -1, 0
	for from, seen, number := 0, 0, 1; ; {
		i := strings.Index(text[from:], block)
		if i < 0 {
			break
		}
		at := from + i
		number += strings.Count(text[seen:at], "\n")
		seen = at
		if first < 0 {
			first, firstLine = at, number
		}
		for n := range parts {
			if changed[number+n] {
				chosen, line = at, number
				break
			}
		}
		if chosen >= 0 {
			break
		}
		from = at + len(block)
	}
	if chosen < 0 {
		chosen, line = first, firstLine
	}
	if chosen < 0 {
		return nil, 0
	}
	start := strings.LastIndexByte(text[:chosen], '\n') + 1
	offset := chosen - start
	for n, part := range parts {
		if n >= MaxLines {
			more = len(parts) - n
			break
		}
		full, _, _ := strings.Cut(text[start:], "\n")
		r := histlineas.Row{Kind: kind, Text: full}
		if kind == '+' {
			r.New = line + n
		} else {
			r.Old = line + n
		}
		at := min(offset, len(full))
		out = append(out, excerpt(r, at, min(len(part), len(full)-at)))
		start, offset = min(start+len(full)+1, len(text)), 0
	}
	return out, more
}
