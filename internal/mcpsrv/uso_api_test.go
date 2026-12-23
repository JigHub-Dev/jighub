package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"testing"

	"jighub/internal/tokens"
)

// La herramienta no admite nombrar otra cuenta: solo pide la propia.
func TestUsoAPIPorMCPEsElPropio(t *testing.T) {
	var vista string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"days":7,"data":[]}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	if _, err := s.apiUsage(ctx, apiUsageIn{Days: 7}); err != nil || vista != "GET /api/v1/user/usage?days=7" {
		t.Errorf("uso: %v %q", err, vista)
	}
}
