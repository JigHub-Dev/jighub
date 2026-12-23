// Package logview corta un registro para quien no puede leerlo entero: el final, un tramo por números de línea o las líneas que
// contienen algo. Lo usan «jh tarea registro» y la herramienta task_runs, con los mismos números.
package logview

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/ajeno"
)

const (
	// MaxLine es lo más que se enseña de una línea: una sola sin saltos no se come el sitio de las demás.
	MaxLine = 2000
	// numbering es lo que ocupan de más el número y el salto de cada línea.
	numbering = 8
)

// Query es qué trozo se quiere. Los topes a cero no limitan.
type Query struct {
	From     int    // primera línea, desde 1; 0: el final o, al buscar, desde el principio
	Search   string // solo las líneas que contengan esto, sin mirar mayúsculas; varias alternativas con «|»
	Context  int    // líneas de alrededor de cada una que se encuentra
	MaxLines int
	MaxBytes int
}

// Line es una línea con su número.
type Line struct {
	N    int
	Text string
}

// View es el trozo pedido.
type View struct {
	Lines []Line
	Total int // líneas del registro
	// Matches son las líneas que casan desde From; solo al buscar.
	Matches int
	// Next es la línea desde la que seguir hacia delante; 0 si no queda nada más.
	Next int
}

// Split parte un registro en sus líneas, sin la vacía del último salto.
func Split(log string) []string {
	log = strings.TrimRight(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	if log == "" {
		return nil
	}
	return strings.Split(log, "\n")
}

// Select saca de log lo que pide q.
func Select(log string, q Query) (out View) {
	defer ajeno.Red("logview", func(error) { out = View{} })
	return selectHere(log, q)
}

func selectHere(log string, q Query) View {
	lines := Split(log)
	v := View{Total: len(lines)}
	full := func(count, size int) bool {
		return q.MaxLines > 0 && count > q.MaxLines || q.MaxBytes > 0 && size > q.MaxBytes
	}
	add := func(i int) Line { return Line{N: i + 1, Text: short(lines[i])} }
	terms := alternatives(q.Search)
	switch {
	case len(terms) > 0:
		first, shown, size := max(q.From, 1)-1, 0, 0 // shown: la primera línea que aún no se ha puesto
		for i := first; i < len(lines); i++ {
			if !contains(lines[i], terms) {
				continue
			}
			v.Matches++
			if v.Next != 0 {
				continue
			}
			var block []Line
			added := 0
			for j := max(i-q.Context, shown, first); j <= min(i+q.Context, len(lines)-1); j++ {
				block = append(block, add(j))
				added += len(block[len(block)-1].Text) + numbering
			}
			// El primer hallazgo va siempre: sin él la llamada siguiente pediría lo mismo.
			if len(v.Lines) > 0 && full(len(v.Lines)+len(block), size+added) {
				v.Next = i + 1
				continue
			}
			v.Lines, size = append(v.Lines, block...), size+added
			if len(block) > 0 {
				shown = block[len(block)-1].N
			}
		}
	case q.From > 0:
		size := 0
		for i := q.From - 1; i < len(lines); i++ {
			l := add(i)
			if size += len(l.Text) + numbering; len(v.Lines) > 0 && full(len(v.Lines)+1, size) {
				v.Next = i + 1
				break
			}
			v.Lines = append(v.Lines, l)
		}
	default:
		size, start := 0, len(lines)
		for start > 0 {
			size += len(short(lines[start-1])) + numbering
			if start < len(lines) && full(len(lines)-start+1, size) {
				break
			}
			start--
		}
		for i := start; i < len(lines); i++ {
			v.Lines = append(v.Lines, add(i))
		}
	}
	return v
}

// Plain son las líneas sin número: para el final de un registro que ya llega recortado, donde contarlas mentiría.
func (v View) Plain() string {
	var b strings.Builder
	for _, l := range v.Lines {
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// Numbered son las líneas con su número delante y «…» donde se salta alguna.
func (v View) Numbered() string {
	var b strings.Builder
	last := 0
	for _, l := range v.Lines {
		if last != 0 && l.N > last+1 {
			b.WriteString("…\n")
		}
		b.WriteString(strconv.Itoa(l.N))
		b.WriteString(": ")
		b.WriteString(l.Text)
		b.WriteByte('\n')
		last = l.N
	}
	return b.String()
}

// Fresh es lo que hay en now que no estaba en seen, para seguir un registro que crece. A uno muy largo se le quita el medio:
// entonces se busca dónde acababa lo ya visto y, si tampoco está, va entero.
func Fresh(seen, now string) string {
	if strings.HasPrefix(now, seen) {
		return now[len(seen):]
	}
	mark := seen[max(len(seen)-256, 0):]
	if i := strings.LastIndex(now, mark); i >= 0 {
		return now[i+len(mark):]
	}
	return now
}

func alternatives(search string) []string {
	var out []string
	for _, t := range strings.Split(strings.ToLower(search), "|") {
		if strings.TrimSpace(t) != "" {
			out = append(out, t)
		}
	}
	return out
}

func contains(line string, terms []string) bool {
	line = strings.ToLower(line)
	for _, t := range terms {
		if strings.Contains(line, t) {
			return true
		}
	}
	return false
}

func short(s string) string {
	if len(s) <= MaxLine {
		return s
	}
	cut := MaxLine
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " […]"
}
