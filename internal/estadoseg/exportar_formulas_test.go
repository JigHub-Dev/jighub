package estadoseg

import (
	"encoding/csv"
	"strings"
	"testing"
)

// Ninguna celda de texto empieza por algo que una hoja de cálculo ejecute: ni el proyecto ni la política ni de dónde sale.
// El tabulador y el retorno de carro se quitan, y lo que quede se trata igual.
func TestCSVDeSeguridadSinFormulas(t *testing.T) {
	for _, start := range []string{"=", "+", "-", "@", "\t", "\r", "\t=", "\r@"} {
		text := start + `HYPERLINK("x";"y"),z`
		var b strings.Builder
		if err := WriteCSV(&b, []ProjectSecurity{{Project: text, Policy: &SecurityPolicyFile{Present: true, Path: text, From: text}}}); err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
		if err != nil || len(rows) != 2 || len(rows[1]) != len(csvColumns) {
			t.Fatalf("%q: %v %q", start, err, rows)
		}
		want := strings.TrimLeft(text, "\t\r")
		if strings.ContainsRune("=+-@", rune(want[0])) {
			want = "'" + want
		}
		for _, i := range []int{0, len(csvColumns) - 2, len(csvColumns) - 1} {
			if rows[1][i] != want {
				t.Errorf("%q, columna %s: %q", start, csvColumns[i], rows[1][i])
			}
		}
	}
}
