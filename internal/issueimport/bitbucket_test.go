package issueimport_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"jighub/internal/issueimport"
)

// Pruebas del cliente de Bitbucket Cloud contra un servidor falso con la forma de la API 2.0. No necesitan base de datos.

func TestBitbucketParse(t *testing.T) {
	for _, in := range []string{"acme/app", "bitbucket.org/acme/app", "https://bitbucket.org/acme/app", "https://ana@bitbucket.org/acme/app.git",
		"https://bitbucket.org/acme/app/src/main/", "https://bitbucket.org/acme/app/pull-requests/3"} {
		r, err := issueimport.ParseBitbucket(in)
		if err != nil || r.Full() != "acme/app" || r.Source() != "bitbucket.org/acme/app" {
			t.Errorf("%q: %+v, %v", in, r, err)
		}
	}
	for _, in := range []string{"", "acme", "acme/..", "http://bitbucket.org/acme/app", "https://otro.test/acme/app",
		"https://ana:clave@bitbucket.org/acme/app", "https://bitbucket.org/acme/app?token=x", "a.b/app", "acme/app/otra"} {
		if r, err := issueimport.ParseBitbucket(in); err == nil {
			t.Errorf("%q no debería aceptarse: %+v", in, r)
		}
	}
}

func TestBitbucketVisibilityInDoubtIsPrivate(t *testing.T) {
	for body, want := range map[string]string{`{"is_private":false}`: "public", `{"is_private":true}`: "private", `{}`: "private", `{"is_private":null}`: "private"} {
		var r issueimport.BitbucketInfo
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatal(err)
		}
		if got := r.Visibility(); got != want {
			t.Errorf("%s: %q, se esperaba %q", body, got, want)
		}
	}
}

func bitbucketClient(base, token string) *issueimport.Bitbucket {
	b := issueimport.NewBitbucket(token, issueimport.BitbucketRepo{Workspace: "acme", Slug: "app"})
	b.Base = base
	return b
}

// otherMachine apunta las cabeceras de autorización de lo que le llegue: no debería llegarle nada.
func otherMachine(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, r.Header.Get("Authorization"))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func TestBitbucketNextPageNeverLeavesTheAPI(t *testing.T) {
	other, got := otherMachine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"values": []any{map[string]any{"full_name": "acme/app"}}, "next": other.URL + "/repositories/acme?page=2"})
	}))
	t.Cleanup(srv.Close)
	err := bitbucketClient(srv.URL, "secreto-de-prueba").Items(context.Background(), "/pullrequests", nil, 0, func(json.RawMessage) error { return nil })
	if err == nil {
		t.Error("una página siguiente en otra máquina no se sigue")
	}
	if len(got()) != 0 {
		t.Errorf("la otra máquina recibió %d peticiones", len(got()))
	}
}

func TestBitbucketRedirectDoesNotTakeTheTokenAway(t *testing.T) {
	other, got := otherMachine(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	if _, err := bitbucketClient(srv.URL, "secreto-de-prueba").Repository(context.Background()); err == nil {
		t.Error("una redirección a otra máquina no se sigue")
	}
	if len(got()) != 0 {
		t.Errorf("la otra máquina recibió %d peticiones", len(got()))
	}
}

func TestBitbucketErrorsDoNotShowTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secreto-de-prueba" || r.URL.RawQuery != "" {
			t.Errorf("cabecera %q, consulta %q", r.Header.Get("Authorization"), r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"falló con secreto-de-prueba"}`))
	}))
	t.Cleanup(srv.Close)
	_, err := bitbucketClient(srv.URL, "secreto-de-prueba").Repository(context.Background())
	if err == nil || errors.Is(err, issueimport.ErrAuth) || strings.Contains(err.Error(), "secreto-de-prueba") {
		t.Errorf("error: %v", err)
	}
}

func TestBitbucketRateLimitAsksToWait(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }))
	t.Cleanup(srv.Close)
	_, err := bitbucketClient(srv.URL, "").Repository(context.Background())
	var rl *issueimport.RateLimitError
	if !errors.As(err, &rl) {
		t.Errorf("error: %v", err)
	}
}
