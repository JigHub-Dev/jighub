package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

// Cerrar con motivo es una sola llamada: el motivo se publica antes y el cierre no lo pierde.
func TestCerrarConMotivoPublicaYCierra(t *testing.T) {
	var seen []string
	s := restoSession(`{"number":1,"state":"closed"}`, &seen)
	ctx := context.Background()

	if _, err := s.setProposalState(ctx, proposalStateInput{Project: "a/b", Proposal: 2, Action: "close", Reason: "sin respuesta desde agosto"}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || !strings.HasPrefix(seen[0], "POST /api/v1/projects/a/b/proposals/2/comments ") || !strings.Contains(seen[0], "sin respuesta desde agosto") ||
		seen[1] != "POST /api/v1/projects/a/b/proposals/2/close" {
		t.Errorf("propuesta: %q", seen)
	}

	seen = nil
	if _, err := s.updateIssue(ctx, updateIssueInput{Project: "a/b", Number: 1, State: "closed", StateReason: "not_planned", Comment: "faltan los datos pedidos"}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || !strings.HasPrefix(seen[0], "POST /api/v1/projects/a/b/issues/1/comments ") || !strings.Contains(seen[0], "faltan los datos pedidos") ||
		!strings.HasPrefix(seen[1], "PATCH /api/v1/projects/a/b/issues/1 ") || strings.Contains(seen[1], `"comment"`) {
		t.Errorf("issue: %q", seen)
	}

	seen = nil
	if _, err := s.updateIssue(ctx, updateIssueInput{Project: "a/b", Number: 1, State: "open", Comment: "sigue fallando"}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || !strings.Contains(seen[0], `"comment":"sigue fallando"`) {
		t.Errorf("al reabrir va en el PATCH: %q", seen)
	}
}
