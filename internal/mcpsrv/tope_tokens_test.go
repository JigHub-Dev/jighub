package mcpsrv

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestElNoDeTokensMalosDiceElTope(t *testing.T) {
	w := httptest.NewRecorder()
	failBadTokens(w, func() int { return 60 }, 7)
	if w.Code != 429 || w.Header().Get("Retry-After") != "7" || !strings.Contains(w.Body.String(), "el máximo es 60 por minuto") ||
		!strings.Contains(w.Body.String(), `"limit_per_minute":60`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
