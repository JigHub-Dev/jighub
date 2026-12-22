package web

import (
	"encoding/csv"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/boards"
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
	d := startCSV(w, "x", []string{"numero", "titulo"}, csvRowCap+7)
	for range csvRowCap + 7 {
		d.write([]string{"1", "a"})
	}
	d.finish(httptest.NewRequest("GET", "/x", nil))
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != csvRowCap+2 || !strings.HasPrefix(rows[len(rows)-1][1], "Cortado:") {
		t.Fatalf("filas %d, última %q", len(rows), rows[len(rows)-1])
	}
	if w.Header().Get("X-Jighub-Truncado") != "true" {
		t.Error("falta la cabecera de cortado")
	}
}

func TestCSVDeTableroNumerosYTextos(t *testing.T) {
	number := boards.Field{ID: uuid.New(), Name: "Puntos", Kind: boards.KindNumber}
	text := boards.Field{ID: uuid.New(), Name: "Nota", Kind: boards.KindText}
	date := boards.Field{ID: uuid.New(), Name: "Entrega", Kind: boards.KindDate}
	it := boards.Item{Title: "=HYPERLINK(\"x\")", Draft: true, Values: map[uuid.UUID]boards.Value{
		number.ID: {Number: -3},
		text.ID:   {Text: "@todos"},
		date.ID:   {Date: time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)},
	}}
	for _, c := range []struct {
		col  ColDef
		want string
	}{
		{ColDef{Key: boards.ColTitle}, "'=HYPERLINK(\"x\")"},
		{ColDef{Key: number.ID.String(), Field: &number}, "-3"},
		{ColDef{Key: text.ID.String(), Field: &text}, "'@todos"},
		{ColDef{Key: date.ID.String(), Field: &date}, "2027-01-31"},
	} {
		if got := boardCSVCell(it, c.col); got != c.want {
			t.Errorf("%s = %q, quería %q", c.col.Key, got, c.want)
		}
	}
}
