package web

import (
	"encoding/csv"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/web/vistas/vbase"
)

func TestCSVTextoNoEsFormula(t *testing.T) {
	for in, want := range map[string]string{
		"=1+1":            "'=1+1",
		"+34 600":         "'+34 600",
		"-2":              "'-2",
		"@ana":            "'@ana",
		"\t=1":            "'=1",
		"\r=1":            "'=1",
		"\u200b=1":        "'=1", // lo invisible se quita antes de mirar por dónde empieza
		"Falla\nel diff":  "Falla el diff",
		"normal = normal": "normal = normal",
		"":                "",
	} {
		if got := csvText(in); got != want {
			t.Errorf("csvText(%q) = %q, quería %q", in, got, want)
		}
	}
}

func TestCSVCortaYLoDice(t *testing.T) {
	w := httptest.NewRecorder()
	d := startCSV(w, "x", []string{"numero", "titulo"}, vbase.CsvRowCap+7)
	for range vbase.CsvRowCap + 7 {
		d.write([]string{"1", "a"})
	}
	d.finish(httptest.NewRequest("GET", "/x", nil))
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != vbase.CsvRowCap+2 || !strings.HasPrefix(rows[len(rows)-1][1], "Cortado:") {
		t.Fatalf("filas %d, última %q", len(rows), rows[len(rows)-1])
	}
	if w.Header().Get("X-Jighub-Truncado") != "true" {
		t.Error("falta la cabecera de cortado")
	}
}
