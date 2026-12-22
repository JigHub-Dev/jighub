package mcpsrv_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/mcpsrv"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Un mensaje grande aparta memoria: sin sitio es un 503 con Retry-After, a cuenta de quien lleva el token. Mientras llega no
// retiene nada.
func TestBigMessageNeedsMemory(t *testing.T) {
	who := uuid.New()
	charge := func(ctx context.Context, _ tokens.Principal) context.Context {
		return authz.WithActor(ctx, func() authz.Actor { return authz.Actor{ID: who} })
	}
	h := mcpsrv.New(mcpsrv.Deps{
		Authenticate: func(context.Context, string, string) (tokens.Principal, error) { return tokens.Principal{}, nil },
		API:          http.NotFoundHandler(),
		Charge:       charge,
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	})
	_, release, err := tope.Heavy.Reserve(charge(context.Background(), tokens.Principal{}), tope.Heavy.Total()*8/25)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	r := httptest.NewRequest(http.MethodPost, "/mcp", &spy{t: t, before: tope.Heavy.Used(), r: strings.NewReader(`"` + strings.Repeat("a", 1<<20) + `"`)})
	r.Header.Set("Authorization", "Bearer x")
	r.Header.Set("Content-Type", "application/json")
	r.ContentLength = 1<<20 + 2
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %v %s", w.Code, w.Header(), w.Body.String())
	}
}

// spy falla si hay memoria apartada de más mientras se lee el cuerpo.
type spy struct {
	t      *testing.T
	r      io.Reader
	before int64
}

func (s *spy) Read(b []byte) (int, error) {
	if used := tope.Heavy.Used(); used > s.before {
		s.t.Errorf("leyendo el cuerpo con %d bytes apartados", used-s.before)
		s.before = used
	}
	return s.r.Read(b)
}
