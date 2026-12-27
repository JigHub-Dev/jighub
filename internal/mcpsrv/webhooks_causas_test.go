package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Un agente ve por qué se apagó, cómo encenderlo, qué hacer con una entrega y cuándo se reintenta.
func TestWebhooksPorMCPDicenQuePaso(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/webhooks"):
			_, _ = io.WriteString(w, `{"data":[{"id":"w","name":"ci","url":"https://ejemplo.com/…","format":"json","events":["*"],"active":true,"paused":true,"paused_reason":"El destino respondió 410 (ya no existe).","secret_hint":"a1b2"}]}`)
		default:
			_, _ = io.WriteString(w, `{"id":"d","event":"ping","state":"pending","attempts":1,"error":"no se pudo conectar con el destino","hint":"Comprueba el servidor.","attempts_left":5,"next_attempt_at":"2026-12-27T10:00:30Z","attempt_log":[{"n":1,"at":"2026-12-27T10:00:00Z","error":"no se pudo conectar con el destino"}]}`)
		}
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	list, err := s.listWebhooks(ctx, webhooksInput{Project: "a/b"})
	for _, want := range []string{"410", "active=true", "a1b2"} {
		if err != nil || !strings.Contains(list, want) {
			t.Errorf("lista sin %q: %v %s", want, err, list)
		}
	}
	one, err := s.webhookDeliveries(ctx, deliveriesInput{Project: "a/b", Webhook: "w", Delivery: "d"})
	for _, want := range []string{"Comprueba el servidor.", "2026-12-27T10:00:30Z", "quedan 5", "Intento 1"} {
		if err != nil || !strings.Contains(one, want) {
			t.Errorf("entrega sin %q: %v %s", want, err, one)
		}
	}
	if strings.Contains(one, "HTTP 0 · intentos") {
		t.Errorf("sin respuesta no hay código: %s", one)
	}
}
