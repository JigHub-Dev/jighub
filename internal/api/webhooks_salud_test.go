package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// La última entrega sale en la lista y solo si la hay; el GET de uno no la lleva, para que su ETag no cambie con cada una.
func TestUltimaEntregaEnElJSON(t *testing.T) {
	out, err := json.Marshal(webhookJSON{})
	if err != nil || strings.Contains(string(out), "last_delivery") {
		t.Fatalf("sin entrega no se enseña: %v %s", err, out)
	}
	out, err = json.Marshal(webhookJSON{LastDelivery: &lastDeliveryJSON{State: "failed", StatusCode: 500}})
	if err != nil || !strings.Contains(string(out), `"last_delivery":{`) || !strings.Contains(string(out), `"status_code":500`) {
		t.Fatalf("con entrega: %v %s", err, out)
	}
}
