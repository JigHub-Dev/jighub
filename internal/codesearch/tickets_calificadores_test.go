package codesearch_test

import (
	"errors"
	"testing"
	"time"

	"jighub/internal/codesearch"
)

func TestTicketsCalificadoresDeIssues(t *testing.T) {
	f, _, err := codesearch.ParseTickets("creado:>2026-12-01 desde:2026-11-01 actualizado:<2026-12-10", "ana")
	day := func(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }
	if err != nil || !f.Since.Equal(day(2)) || !f.UpdatedUntil.Equal(day(10)) {
		t.Fatalf("%v %+v", err, f)
	}
	// Lo que esta búsqueda no filtra se rechaza en vez de dar de más.
	for _, q := range []string{"-etiqueta:bug", "-autor:ana", "etiqueta:a,b", "autor:a,b", "comenta:ana", "involucra:ana", "cerrado:2026-12-01"} {
		_, _, err := codesearch.ParseTickets(q, "ana")
		var bad *codesearch.QueryError
		if !errors.As(err, &bad) {
			t.Errorf("%q: se esperaba un error de consulta, no %v", q, err)
		}
	}
}
