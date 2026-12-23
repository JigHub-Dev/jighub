package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// Con choques, o sin nada que escribir, no se dice «estás al día» si el original va por delante.
func TestLoNuevoDelOriginalDiceElRetrasoYLosChoques(t *testing.T) {
	body := ""
	fake := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
	ctx := context.Background()
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	for name, c := range map[string]struct{ body, want string }{
		"choque": {`{"origin":"a/b","from":2,"to":5,"tip":5,"files":[],"clashes":["x.go"],"resolve":"PASOS"}`, "PASOS"},
		"igual":  {`{"origin":"a/b","from":2,"to":5,"tip":5,"files":[]}`, "from=2 y to=5"},
		"espera": {`{"origin":"a/b","from":2,"to":5,"tip":5,"files":[],"waiting":"A1"}`, "espera aprobación"},
		"config": {`{"origin":"a/b","from":2,"to":5,"tip":5,"files":[],"excluded":["jig.toml"]}`, "solo cambia jig.toml"},
	} {
		body = c.body
		out, err := s.upstreamChanges(ctx, upstreamInput{Project: "c/d"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(out, "3 cambio(s) por delante") || !strings.Contains(out, c.want) || strings.Contains(out, "estás al día") {
			t.Errorf("%s: %s", name, out)
		}
	}
}
