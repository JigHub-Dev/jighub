// Package celdas compara dos versiones de una tabla CSV/TSV o de un cuaderno de Jupyter por filas, celdas y salidas, no por
// líneas (docs/diseno/CAMBIOS-POR-CELDAS.md). No ejecuta nada y solo devuelve texto plano e imágenes rasterizadas
// comprobadas. Todo lo que sale tiene tope, y lo que se deja fuera se dice en Notes.
package celdas

import (
	"context"
	"strings"
	"unicode/utf8"

	"jighub/internal/blame"
)

// Result es lo que pinta la isla. Si Why no está vacío no hay comparación y la persona mira las líneas.
type Result struct {
	Kind     string   `json:"kind"` // "tabla" | "cuaderno"
	Why      string   `json:"why,omitempty"`
	Notes    []string `json:"notes,omitempty"`
	Table    *Table   `json:"table,omitempty"`
	Notebook *NB      `json:"notebook,omitempty"`
}

// Operaciones de una fila, una columna o una celda. «gap» es un tramo sin cambios que no se manda.
const (
	opSame = ""
	opAdd  = "add"
	opDel  = "del"
	opMod  = "mod"
	opRen  = "ren"
	opGap  = "gap"
)

// intern da el mismo número a textos iguales, para alinear sin volver a compararlos enteros.
type intern map[string]int32

func (in intern) id(s string) int32 {
	n, ok := in[s]
	if !ok {
		n = int32(len(in))
		in[s] = n
	}
	return n
}

// step es un paso del alineado: i es el índice en la versión de antes y j en la de ahora; -1 si no está en ese lado.
type step struct {
	i, j int
	same bool
}

// align alinea dos listas con el diff de líneas de internal/blame, que tiene tope de trabajo. Dentro de cada tramo distinto,
// pair empareja en orden lo quitado con lo nuevo (una fila o celda «modificada»); score puntúa cuánto se parecen y 0 es «nada».
// approx dice que había tantas diferencias que el alineado puede no ser el mejor.
func align(ctx context.Context, a, b []int32, score func(i, j, dels, adds int) int) (steps []step, approx bool, err error) {
	match, err := blame.Match(ctx, a, b)
	if err != nil {
		return nil, false, err
	}
	const lookAhead = 20
	i := 0
	var adds []int
	matched := 0
	flush := func(upTo int) {
		dels := upTo - i
		k := 0 // siguiente añadido sin colocar
		for ; i < upTo; i++ {
			best, bestScore := -1, 0
			for c := k; score != nil && c < len(adds) && c < k+lookAhead; c++ {
				if sc := score(i, adds[c], dels, len(adds)); sc > bestScore {
					best, bestScore = c, sc
				}
			}
			if best < 0 {
				steps = append(steps, step{i: i, j: -1})
				continue
			}
			for ; k < best; k++ {
				steps = append(steps, step{i: -1, j: adds[k]})
			}
			steps = append(steps, step{i: i, j: adds[best]})
			k = best + 1
		}
		for ; k < len(adds); k++ {
			steps = append(steps, step{i: -1, j: adds[k]})
		}
		adds = adds[:0]
	}
	for j, m := range match {
		if m < 0 {
			adds = append(adds, j)
			continue
		}
		flush(m)
		steps = append(steps, step{i: m, j: j, same: true})
		i = m + 1
		matched++
	}
	flush(len(a))
	// blame.Match da por reescrito el tramo central cuando pasa de 2000 ediciones.
	return steps, len(a)-matched+len(b)-matched > 2000, nil
}

// clip corta s a n caracteres y dice si quedó algo fuera.
func clip(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	c := 0
	for i := range s {
		if c == n {
			return s[:i] + "…", true
		}
		c++
	}
	return s, false
}

// clipPair corta dos versiones de un texto dejando a la vista dónde empiezan a diferir: un cambio en el carácter 900 de una
// celda no puede quedar fuera del recorte.
func clipPair(a, b string, n int) (string, string, bool) {
	if utf8.RuneCountInString(a) <= n && utf8.RuneCountInString(b) <= n {
		return a, b, false
	}
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	for p > 0 && p < len(a) && !utf8.RuneStart(a[p]) {
		p--
	}
	start := p
	for back := 0; start > 0 && back < n/5; back++ {
		_, size := utf8.DecodeLastRuneInString(a[:start])
		start -= size
	}
	window := func(s string) string {
		out, _ := clip(s[min(start, len(s)):], n)
		if start > 0 {
			out = "…" + out
		}
		return out
	}
	return window(a), window(b), true
}

func addNote(r *Result, note string) {
	for _, n := range r.Notes {
		if n == note {
			return
		}
	}
	r.Notes = append(r.Notes, note)
}

func blank(data []byte) bool {
	return len(strings.TrimSpace(strings.TrimPrefix(string(data[:min(len(data), 64)]), "\ufeff"))) == 0 && len(data) <= 64
}
