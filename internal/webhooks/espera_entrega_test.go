package webhooks_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestRetryAfterDeCualquierReceptorYPausaQueConservaLaRespuesta(t *testing.T) {
	e := setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "en mantenimiento")
	}))
	defer srv.Close()
	h, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "ocupado", URL: srv.URL, Events: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	e.s.Inline = false
	d, err := e.q.InsertDelivery(e.ctx, store.InsertDeliveryParams{WebhookID: h.ID, EventID: mustUUID(), EventType: "land.created", Payload: []byte(`{"id":"x","type":"land.created","data":{}}`)})
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.s.Deliver(e.ctx, d.ID, 1, webhooks.MaxAttempts)
	if err != nil || !res.Retry || res.After != 10*time.Minute {
		t.Fatalf("503 con Retry-After: %+v %v", res, err)
	}
	got, err := e.s.GetDelivery(e.ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	left, next := h.Retries(got)
	if next == nil || got.LastAttemptAt == nil || next.Sub(*got.LastAttemptAt) != 10*time.Minute || left != webhooks.MaxAttempts-1 {
		t.Fatalf("cuándo sale: quedan %d, %v (último %v)", left, next, got.LastAttemptAt)
	}

	if _, err := e.s.SetActive(e.ctx, h.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Deliver(e.ctx, d.ID, 2, webhooks.MaxAttempts); err != nil {
		t.Fatal(err)
	}
	got, err = e.s.GetDelivery(e.ctx, d.ID)
	if err != nil || got.State != "failed" || got.Error != "el webhook estaba pausado" || got.StatusCode != http.StatusServiceUnavailable || got.ResponseExcerpt != "en mantenimiento" {
		t.Fatalf("cerrada por pausa: %+v %v", got, err)
	}
}
