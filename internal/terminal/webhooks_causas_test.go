package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// jh dice cómo encender un webhook parado y qué hacer con una entrega que no llegó.
func TestWebhooksDicenQuePaso(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/deliveries/") {
			_, _ = w.Write([]byte(`{"id":"ab-2","event":"ping","state":"pending","attempts":1,"hint":"Comprueba el servidor.","attempts_left":5,"next_attempt_at":"2026-12-27T10:00:30Z","attempt_log":[{"n":1,"error":"no se pudo conectar con el destino"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"ab-1","name":"n","active":true,"paused":true,"paused_reason":"El destino respondió 410 (ya no existe).","secret_hint":"a1b2"}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden []string
		salen []string
	}{
		{[]string{"webhook", "ver", "o/p", "ab-1"}, []string{"410", "webhook editar o/p ab-1 --encender", "termina en a1b2"}},
		{[]string{"webhook", "entrega", "o/p", "ab-1", "ab-2"}, []string{"Qué hacer: Comprueba el servidor.", "(quedan 5)", "sin respuesta"}},
	} {
		code, out, errs := correr(dir, c.orden...)
		for _, want := range c.salen {
			if code != salidaBien || !strings.Contains(out, want) {
				t.Errorf("%v sin %q: %d %s %s", c.orden, want, code, out, errs)
			}
		}
	}
}
