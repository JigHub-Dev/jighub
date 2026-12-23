package webhooks_test

import (
	"testing"

	"jighub/internal/notify"
	"jighub/internal/webhooks"
)

// Quien recoge eventos sabe de qué se habla y dónde mirarlo, igual que quien recibe el webhook.
func TestLosEventosDelHubTraenIdentificadorYEnlace(t *testing.T) {
	const base = "https://h/a/b"
	tx := int64(9)
	data := func(kind notify.Kind, subject string, at *int64, in map[string]any) map[string]any {
		webhooks.CompleteHubData(string(kind), subject, at, in, base)
		return in
	}
	if d := data(notify.KindIncident, "4", nil, map[string]any{}); d["id"] != "4" || d["url"] != base+"/verificacion" {
		t.Fatalf("incidente: %v", d)
	}
	if d := data(notify.KindRevert, "@7", &tx, map[string]any{"revierte": float64(7)}); d["tx"] != float64(7) || d["revert_tx"] != tx || d["url"] != base+"/cambio/9" {
		t.Fatalf("reversión: %v", d)
	}
	if d := data(notify.KindIncidentClosed, "incidente 5 en v1", nil, map[string]any{"trunk": "v1"}); d["id"] != "incidente 5" || d["trunk"] != "v1" || d["url"] != base+"/troncos?tronco=v1#incidente-5" {
		t.Fatalf("incidente de un tronco: %v", d)
	}
	if d := data(notify.KindRevert, "v1@7", nil, map[string]any{"revierte": float64(7), "trunk": "v1", "revert_tx": float64(9)}); d["tx"] != float64(7) || d["revert_tx"] != uint64(9) || d["url"] != base+"/comparar/v1@8..9" {
		t.Fatalf("reversión en un tronco: %v", d)
	}
	if d := data(notify.KindApproval, "v2:A3", nil, map[string]any{"tronco": "v2", "aprobacion": "A3"}); d["id"] != "A3" || d["trunk"] != "v2" || d["url"] != base+"/aprobaciones" {
		t.Fatalf("aprobación: %v", d)
	}
	if d := data(notify.KindLand, "", &tx, map[string]any{}); d["tx"] != tx || d["url"] != base+"/cambio/9" {
		t.Fatalf("land: %v", d)
	}
	if d := data(notify.KindDecision, "v2:A3", nil, map[string]any{"estado": "rejected", "decidio": "ana", "retirada": true}); d["id"] != "A3" || d["trunk"] != "v2" || d["state"] != "withdrawn" || d["by"] != "ana" {
		t.Fatalf("decisión: %v", d)
	}
	if webhooks.CompleteHubData(string(notify.KindDecision), "version-1.0", nil, map[string]any{}, base) {
		t.Fatal("un aviso que no es de una aprobación no se cuenta como decisión")
	}
}
