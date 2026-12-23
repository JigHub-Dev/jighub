package tabular

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

var foldAccents = strings.NewReplacer("á", "a", "à", "a", "ä", "a", "é", "e", "è", "e", "ë", "e", "í", "i", "ì", "i", "ï", "i",
	"ó", "o", "ò", "o", "ö", "o", "ú", "u", "ù", "u", "ü", "u", "ñ", "n")

// fold pasa a minúsculas y sin tildes, para comparar como lo haría quien busca.
func fold(s string) string { return foldAccents.Replace(strings.ToLower(s)) }

// sortKey es la celda por la que se ordena. class: 0 número, 1 texto, 2 vacía.
type sortKey struct {
	class int
	num   float64
	text  string
	row   int
}

// Select devuelve los índices de las filas que contienen filter en alguna celda (sin mirar mayúsculas ni tildes), ordenadas
// por la columna col (desde 1; 0 o fuera de la tabla, en el orden del archivo). En una columna numérica van primero los
// números y después lo que no lo es; las celdas vacías quedan al final en los dos sentidos. La tabla no se toca.
func (t *Table) Select(filter string, col int, desc bool) []int {
	return t.SelectIn(filter, 0, col, desc)
}

// SelectIn es Select mirando el filtro solo en la columna in (desde 1; 0 o fuera de la tabla, en todas).
func (t *Table) SelectIn(filter string, in, col int, desc bool) []int {
	want := fold(strings.TrimSpace(filter))
	rows := make([]int, 0, len(t.Rows))
	for i, row := range t.Rows {
		cells := row
		if in > 0 && in <= t.Cols {
			cells = row[min(in-1, len(row)):min(in, len(row))] // una fila corta no tiene esa celda
		}
		if want == "" || slices.ContainsFunc(cells, func(c string) bool { return strings.Contains(fold(c), want) }) {
			rows = append(rows, i)
		}
	}
	if col < 1 || col > t.Cols {
		return rows
	}
	c := col - 1
	keys := make([]sortKey, len(rows))
	for n, i := range rows {
		k := sortKey{class: 2, row: i}
		if c < len(t.Rows[i]) {
			if v := strings.TrimSpace(t.Rows[i][c]); v != "" {
				k.class, k.text = 1, v
				if t.Numeric[c] && IsNumber(v) {
					k.class = 0
					k.num, _ = strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
				} else {
					k.text = fold(v)
				}
			}
		}
		keys[n] = k
	}
	slices.SortFunc(keys, func(a, b sortKey) int {
		if a.class != b.class {
			return cmp.Compare(a.class, b.class)
		}
		d := cmp.Compare(a.num, b.num)
		if a.class == 1 {
			d = strings.Compare(a.text, b.text)
		}
		if desc {
			d = -d
		}
		if d != 0 {
			return d
		}
		return cmp.Compare(a.row, b.row)
	})
	for n := range keys {
		rows[n] = keys[n].row
	}
	return rows
}
