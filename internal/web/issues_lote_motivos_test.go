package web

import (
	"testing"

	"jighub/internal/accounts"
)

// Un lote grande de etiquetas topa con el límite por hora: el motivo lo dice, no un «no se pudo aplicar».
func TestIssuesBulkReasonForRateLimit(t *testing.T) {
	if got := bulkReasonCode(&accounts.Error{Kind: accounts.KindRate}); got != "tope" {
		t.Fatalf("motivo del tope: %q", got)
	}
	if _, ok := bulkReasons["tope"]; !ok {
		t.Fatal("el motivo «tope» no tiene texto")
	}
}
