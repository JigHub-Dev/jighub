package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Sin confirm la petición es un ensayo.
func TestCopiarAjustesPorMCPEnsayaPorOmision(t *testing.T) {
	var cuerpo string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		cuerpo = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"applied":false,"results":[]}`)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	out, err := s.copySettings(ctx, copySettingsIn{Org: "o", Source: "a", Projects: []string{"b"}, Settings: []string{"labels"}})
	if err != nil || !strings.Contains(cuerpo, `"dry_run":true`) || !strings.Contains(out, "Ensayo") {
		t.Errorf("ensayo: %v %q %q", err, cuerpo, out)
	}
}
