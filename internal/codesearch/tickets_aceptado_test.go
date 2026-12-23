package codesearch_test

import (
	"testing"

	"jighub/internal/codesearch"
)

// `is:aceptado` es de issues: la búsqueda conjunta deja fuera las propuestas y no lo admite junto a ellas.
func TestBuscarTicketsAceptados(t *testing.T) {
	f, _, err := codesearch.ParseTickets("is:open is:aceptado", "ana")
	if err != nil || !f.Accepted || !f.Issues || f.Proposals || f.State != "open" || f.Text != "" {
		t.Fatalf("filtro: %+v %v", f, err)
	}
	if _, _, err := codesearch.ParseTickets("is:propuesta is:aceptado", "ana"); err == nil {
		t.Fatal("una propuesta no se acepta: debía rechazarlo")
	}
}
