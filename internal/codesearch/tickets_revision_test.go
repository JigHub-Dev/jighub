package codesearch_test

import (
	"errors"
	"testing"

	"jighub/internal/codesearch"
)

// Los filtros de revisión son de propuestas; los que miran cómo va una abierta la dan por abierta.
func TestConsultaPorRevision(t *testing.T) {
	for query, want := range map[string]codesearch.TicketFilter{
		"is:cambios-pedidos autor:yo": {Review: "cambios-pedidos", State: "open"},
		"is:approved":                 {Review: "aprobada", State: "open"},
		"is:sin-revisar":              {Review: "sin-revisar"},
		"is:stale is:open":            {Stale: true, State: "open"},
		"is:esperando is:propuesta":   {Waiting: true, State: "open"},
		"is:blocked":                  {Blocked: true, State: "open"},
	} {
		f, _, err := codesearch.ParseTickets(query, "ana")
		if err != nil || f.Issues || !f.Proposals || f.Review != want.Review || f.State != want.State || f.Stale != want.Stale || f.Waiting != want.Waiting || f.Blocked != want.Blocked {
			t.Errorf("%q: %v %+v", query, err, f)
		}
	}
	for _, query := range []string{"is:cambios-pedidos is:closed", "is:aprobada is:unida", "is:esperando is:issue", "is:bloqueada is:closed", "is:sin-revisar asignado:ana"} {
		_, _, err := codesearch.ParseTickets(query, "ana")
		var bad *codesearch.QueryError
		if !errors.As(err, &bad) {
			t.Errorf("%q: se esperaba un error de consulta, no %v", query, err)
		}
	}
}
