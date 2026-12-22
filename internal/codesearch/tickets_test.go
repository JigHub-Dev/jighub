package codesearch_test

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/codesearch"
)

func TestConsultaDeIssuesYPropuestas(t *testing.T) {
	f, q, err := codesearch.ParseTickets(`"El Login" is:abierta autor:yo etiqueta:Bug org:acme desde:2026-12-01 hasta:2026-12-01`, "ana")
	if err != nil {
		t.Fatal(err)
	}
	if !f.Issues || !f.Proposals || f.State != "open" || f.Author != "ana" || f.Text != "el login" || len(f.Labels) != 1 || f.Labels[0] != "bug" ||
		q.Org != "acme" || f.Until.Sub(f.Since).Hours() != 24 {
		t.Fatalf("%+v %+v", f, q)
	}
	for query, want := range map[string][2]bool{ // issues, propuestas
		"is:issue":          {true, false},
		"asignado:ana":      {true, false},
		"tipo:pregunta":     {true, false},
		"tipo:propuesta":    {false, true},
		"is:pr":             {false, true},
		"is:unida":          {false, true},
		"is:borrador":       {false, true},
		"is:open is:agente": {true, true},
	} {
		f, _, err := codesearch.ParseTickets(query, "ana")
		if err != nil || f.Issues != want[0] || f.Proposals != want[1] {
			t.Errorf("%q: %v %+v", query, err, f)
		}
	}
	for _, query := range []string{"", "   ", "hito:v1", "columna:doing", "is:fijado", "is:unida is:open", "asignado:ana is:unida",
		"desde:ayer", strings.Repeat("x ", 40), strings.Repeat("x", 301)} {
		_, _, err := codesearch.ParseTickets(query, "ana")
		var bad *codesearch.QueryError
		if !errors.As(err, &bad) {
			t.Errorf("%q: se esperaba un error de consulta, no %v", query, err)
		}
	}
}
