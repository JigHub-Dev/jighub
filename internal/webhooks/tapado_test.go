package webhooks_test

import (
	"strings"
	"testing"

	_ "jighub/internal/claves" // pone el detector
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Una entrega guardada antes, con la clave en claro, sale tapada al reenviarla, y el historial la enseña tapada.
func TestUnaEntregaGuardadaSaleTapada(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	// Falsa y armada aquí, para que ningún detector la vea escrita en el repositorio.
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "ci", URL: r.srv.URL, Format: "json", Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "slack"} {
		if _, err := e.pool.Exec(e.ctx, "UPDATE webhooks SET format = $2 WHERE id = $1", h.ID, format); err != nil {
			t.Fatal(err)
		}
		old, err := e.q.InsertDelivery(e.ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: mustUUID(), EventType: webhooks.LandCreated, ProjectID: &e.p.ID,
			Payload: []byte(`{"id":"1","type":"land.created","created_at":"2026-01-01T00:00:00Z","org":"acme","data":{"tx":3,"motive":"usa ` + token + `","task":"rotar ` + token + `"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		before := r.count()
		if _, err := e.s.Deliver(e.ctx, old.ID, 1, 1); err != nil {
			t.Fatal(err)
		}
		if r.count() != before+1 {
			t.Fatalf("%s: no salió", format)
		}
		body := string(r.hits[before].body)
		if strings.Contains(body, token[4:20]) || !strings.Contains(body, "[clave tapada: Token de GitHub]") {
			t.Errorf("%s: salió sin tapar", format)
		}
		got, err := e.s.GetDelivery(e.ctx, old.ID)
		if err != nil || strings.Contains(string(got.Payload), token[4:20]) {
			t.Errorf("%s: el historial la enseña: %v", format, err)
		}
	}
}
