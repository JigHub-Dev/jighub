package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Un 429 de una llamada interna dice cuándo volver aunque el mensaje de la ruta no lo traiga, y una sola vez.
func TestUn429InternoDiceCuandoVolver(t *testing.T) {
	for msg, want := range map[string]string{
		"Hay demasiados.":           "Hay demasiados. Espera 12 s.",
		"Hay demasiados. Espera 1.": "Hay demasiados. Espera 1.",
	} {
		api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"code":"rate_limited","message":"`+msg+`"}}`)
		})
		ctx := context.Background()
		s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
		err := s.get(ctx, "/api/v1/user", nil)
		if err == nil || !strings.HasPrefix(err.Error(), want) || strings.Count(err.Error(), "Espera") != 1 {
			t.Errorf("%q: %v", msg, err)
		}
	}
}
