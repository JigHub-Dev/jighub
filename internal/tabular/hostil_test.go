package tabular

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte("a,b\n1,2\n"), "1", 0, false)
	f.Add([]byte("\"a;b\n;;;\n\t|"), "", -1, true)
	f.Add([]byte(strings.Repeat(",", 2000)+"\n1\n"), "x", 5000, false)
	f.Fuzz(func(t *testing.T, data []byte, filter string, col int, desc bool) {
		table, err := Parse(data, 0)
		if err != nil {
			return
		}
		if table.Cols > maxCols || table.Cols*(len(table.Rows)+1) > maxCells {
			t.Fatalf("%d columnas y %d filas", table.Cols, len(table.Rows))
		}
		table.Select(filter, col, desc)
		table.SelectIn(filter, col, col, desc)
	})
}
