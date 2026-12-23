package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Un 429 sin Retry-After de la ruta sale con uno; el que la ruta puso se respeta.
func TestTodo429DiceCuandoVolver(t *testing.T) {
	for own, want := range map[string]string{"": "60", "7": "7"} {
		rec := httptest.NewRecorder()
		b := &bufWriter{w: rec, h: rec.Header()}
		if own != "" {
			b.Header().Set("Retry-After", own)
		}
		fail(b, http.StatusTooManyRequests, "rate_limited", "espera")
		b.flush(rec, httptest.NewRequest(http.MethodPost, "/api/v1/x", nil))
		if got := rec.Header().Get("Retry-After"); rec.Code != http.StatusTooManyRequests || got != want {
			t.Errorf("con %q: %d, Retry-After %q", own, rec.Code, got)
		}
	}
}
