package mantenimiento

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/dbtest"
)

func TestExempt(t *testing.T) {
	for _, c := range []struct {
		method, path string
		pasa         bool
	}{
		{"GET", "/org/proj", true},
		{"HEAD", "/api/v1/projects", true},
		{"POST", "/entrar/fin", true},
		{"POST", "/sso/abc/saml/acs", true},
		{"POST", "/oauth/token", true},
		{"POST", "/org/proj/issues", false},
		{"POST", "/api/v1/projects", false},
		{"DELETE", "/scim/v2/Users/1", false},
		{"POST", "/oauth/register", false},
		{"POST", "/entrarx/y", false},
		{"POST", "/mcp", true},
		{"PUT", "/api/v1/instance/maintenance", true},
		{"DELETE", "/api/v1/instance/maintenance", true},
		{"POST", "/api/v1/instance/jobs/retry", false},
	} {
		if Exempt(c.method, c.path) != c.pasa {
			t.Errorf("%s %s: %v", c.method, c.path, !c.pasa)
		}
	}
}

func TestGate(t *testing.T) {
	on, falla := false, false
	now := time.Unix(1000, 0)
	g := &Gate{now: func() time.Time { return now }, read: func(context.Context) (State, error) {
		if falla {
			return State{}, errors.New("sin base")
		}
		return State{On: on, Message: "volvemos a las 9"}, nil
	}}
	h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	pide := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if c := pide("POST", "/a/b/issues").Code; c != http.StatusNoContent {
		t.Fatalf("apagado: %d", c)
	}
	on = true
	if c := pide("POST", "/a/b/issues").Code; c != http.StatusNoContent {
		t.Errorf("antes de volver a leer: %d", c)
	}
	now = now.Add(ttl)
	w := pide("POST", "/api/v1/x")
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"error":{"code":"maintenance","message":"volvemos a las 9. No se escribió nada`) ||
		!strings.Contains(w.Body.String(), `"retry_after_seconds":120`) {
		t.Errorf("encendido: %d %s", w.Code, w.Body)
	}
	if c := pide("GET", "/a/b").Code; c != http.StatusNoContent {
		t.Errorf("leer: %d", c)
	}
	falla, now = true, now.Add(ttl)
	if c := pide("POST", "/a/b/issues").Code; c != http.StatusServiceUnavailable {
		t.Errorf("sin base se mantiene lo último: %d", c)
	}
}

func TestBanner(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	banner := func() string {
		s, err := ReadState(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return s.Banner()
	}
	if b := banner(); b != "" {
		t.Errorf("sin nada puesto: %q", b)
	}
	if _, err := Enable(ctx, pool, "parados"); err != nil || banner() != "parados" {
		t.Errorf("con mantenimiento: %q %v", banner(), err)
	}
	if _, err := Disable(ctx, pool); err != nil || banner() != "" {
		t.Errorf("al quitarlo: %q %v", banner(), err)
	}
}

func TestEnableDisable(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	if m, err := Enable(ctx, pool, "  a las\n9  "); err != nil || m != "a las 9" {
		t.Fatalf("encender: %q %v", m, err)
	}
	if m, on, err := Read(ctx, pool); err != nil || !on || m != "a las 9" {
		t.Fatalf("leer: %q %v %v", m, on, err)
	}
	if estaba, err := Disable(ctx, pool); err != nil || !estaba {
		t.Fatalf("quitar: %v %v", estaba, err)
	}
	if _, on, err := Read(ctx, pool); err != nil || on {
		t.Fatalf("quitado: %v %v", on, err)
	}
}

// Cada cliente recibe la negativa con la forma que sabe leer: si no, el aviso se pierde.
func TestRefusalShapes(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"/api/v1/projects", `"code":"maintenance"`},
		{"/scim/v2/Users", `"detail":"obras"`},
		{"/registry/npm/@a/b", `"error":"obras"`},
		{"/org/proj/issues", ""},
	} {
		_, body := refusal(c.path, "obras")
		if c.want == "" {
			if body != nil {
				t.Errorf("%s: %v", c.path, body)
			}
			continue
		}
		b, err := json.Marshal(body)
		if err != nil || !strings.Contains(string(b), c.want) {
			t.Errorf("%s: %s %v", c.path, b, err)
		}
	}
}
