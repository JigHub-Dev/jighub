package jighub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// newTest levanta un servidor falso y un cliente que no espera de verdad entre reintentos: guarda las esperas pedidas.
func newTest(t *testing.T, h http.HandlerFunc, opts ...Option) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL, opts...)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return c, &waits
}

const changesPath = "/api/v1/projects/acme/api/changes"

func TestListAllFollowsCursor(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != changesPath {
			t.Errorf("ruta inesperada %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer jh_pat_x" {
			t.Errorf("falta el token: %q", r.Header.Get("Authorization"))
		}
		if r.URL.Query().Get("limit") != "2" || r.URL.Query().Get("agent") != "refactor" {
			t.Errorf("parámetros perdidos entre páginas: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"data":[{"tx":5},{"tx":4}],"next_cursor":"c2"}`)
		case "c2":
			fmt.Fprint(w, `{"data":[{"tx":3},{"tx":2}],"next_cursor":"c3"}`)
		case "c3":
			fmt.Fprint(w, `{"data":[{"tx":1}],"next_cursor":null}`)
		default:
			t.Errorf("cursor inesperado %q", r.URL.Query().Get("cursor"))
		}
	}, WithToken("jh_pat_x"))

	var got []int64
	for ch, err := range c.Changes.ListAll(context.Background(), "acme", "api", &ChangesListOptions{Limit: 2, Agent: "refactor"}) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ch.Tx)
	}
	want := []int64{5, 4, 3, 2, 1}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if calls.Load() != 3 {
		t.Fatalf("se esperaban 3 peticiones, hubo %d", calls.Load())
	}
}

func TestListAllStopsEarlyAndOnEmptyPage(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		// Como el listado de eventos: siempre trae cursor, y una página vacía es el final.
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprint(w, `{"data":[{"tx":2},{"tx":1}],"next_cursor":"c2"}`)
			return
		}
		fmt.Fprint(w, `{"data":[],"next_cursor":"c2"}`)
	})
	n := 0
	for _, err := range c.Changes.ListAll(context.Background(), "acme", "api", nil) {
		if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != 2 || calls.Load() != 2 {
		t.Fatalf("elementos %d, peticiones %d; se esperaba 2 y 2", n, calls.Load())
	}

	calls.Store(0)
	for range c.Changes.ListAll(context.Background(), "acme", "api", nil) {
		break // quien corta el bucle no provoca más peticiones
	}
	if calls.Load() != 1 {
		t.Fatalf("tras break hubo %d peticiones, se esperaba 1", calls.Load())
	}
}

// Con filtros, `changes` puede dar una página vacía y seguir habiendo: con un cursor nuevo se sigue.
func TestListAllFollowsEmptyPageWithNewCursor(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprint(w, `{"data":[],"next_cursor":"c2"}`)
		case "c2":
			fmt.Fprint(w, `{"data":[{"tx":1}],"next_cursor":null}`)
		default:
			t.Errorf("cursor inesperado %q", r.URL.Query().Get("cursor"))
		}
	})
	var got []int64
	for ch, err := range c.Changes.ListAll(context.Background(), "acme", "api", &ChangesListOptions{Path: "a.go"}) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ch.Tx)
	}
	if fmt.Sprint(got) != "[1]" {
		t.Fatalf("got %v, want [1]", got)
	}
}

func TestListAllDeliversPageError(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			fmt.Fprint(w, `{"data":[{"tx":2}],"next_cursor":"mala"}`)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"code":"invalid_cursor","message":"cursor inválido"}}`)
	})
	var oks int
	var last error
	for _, err := range c.Changes.ListAll(context.Background(), "acme", "api", nil) {
		if err != nil {
			last = err
			continue
		}
		oks++
	}
	var e *Error
	if !errors.As(last, &e) || e.Code != "invalid_cursor" || e.Status != 400 {
		t.Fatalf("error inesperado: %v", last)
	}
	if oks != 1 {
		t.Fatalf("elementos antes del error: %d", oks)
	}
}

func TestTypedError(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "hdr-1")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":{"code":"not_found","message":"no existe","request_id":"req-9","details":{"campo":"tx"}}}`)
	})
	_, err := c.Projects.Get(context.Background(), "acme", "api")
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("no es *Error: %v", err)
	}
	if e.Status != 404 || e.Code != "not_found" || e.Message != "no existe" || e.RequestID != "req-9" || e.Details == nil {
		t.Fatalf("campos mal leídos: %+v", e)
	}
	if !IsNotFound(err) || IsForbidden(err) || IsUnauthorized(err) || IsRateLimited(err) {
		t.Fatal("los ayudantes Is* no coinciden con el estado")
	}
	// Envuelto en otro error, errors.As sigue encontrándolo.
	if !IsNotFound(fmt.Errorf("al abrir: %w", err)) {
		t.Fatal("IsNotFound no atraviesa %w")
	}
}

func TestErrorWithoutAPIEnvelope(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "proxy-7")
		http.Error(w, "bad gateway", http.StatusBadGateway)
	})
	_, err := c.Projects.Get(context.Background(), "acme", "api")
	var e *Error
	if !errors.As(err, &e) || e.Status != 502 || e.Code != "" || e.Message != "bad gateway" || e.RequestID != "proxy-7" {
		t.Fatalf("error inesperado: %v (%+v)", err, e)
	}
}

func TestRetryOn429HonorsRetryAfter(t *testing.T) {
	var calls atomic.Int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"code":"rate_limited","message":"despacio"}}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"tx":1}],"next_cursor":null}`)
	})
	var resp Response
	page, err := c.Changes.List(context.Background(), "acme", "api", nil, WithResponse(&resp))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 1 || calls.Load() != 3 || resp.Attempts != 3 || resp.StatusCode != 200 {
		t.Fatalf("datos %d, peticiones %d, intentos %d, estado %d", len(page.Data), calls.Load(), resp.Attempts, resp.StatusCode)
	}
	if len(*waits) != 2 || (*waits)[0] != 3*time.Second || (*waits)[1] != 3*time.Second {
		t.Fatalf("esperas %v, se esperaban dos de 3 s", *waits)
	}
}

func TestRetryWithoutHeaderBacksOff(t *testing.T) {
	var calls atomic.Int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `{"data":[],"next_cursor":null}`)
	})
	if _, err := c.Changes.List(context.Background(), "acme", "api", nil); err != nil {
		t.Fatal(err)
	}
	if len(*waits) != 2 || (*waits)[0] != time.Second || (*waits)[1] != 2*time.Second {
		t.Fatalf("esperas %v, se esperaban 1 s y 2 s", *waits)
	}
}

func TestRetryGivesUpAfterMaxRetries(t *testing.T) {
	var calls atomic.Int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"code":"rate_limited","message":"despacio"}}`)
	}, WithMaxRetries(2))
	_, err := c.Changes.List(context.Background(), "acme", "api", nil)
	var e *Error
	if !errors.As(err, &e) || !IsRateLimited(err) || e.Code != "rate_limited" || e.RetryAfter != time.Second {
		t.Fatalf("error inesperado: %v", err)
	}
	if calls.Load() != 3 || len(*waits) != 2 {
		t.Fatalf("peticiones %d, esperas %d; se esperaban 3 y 2", calls.Load(), len(*waits))
	}
}

func TestNoRetryWhenRetryAfterExceedsMaxWait(t *testing.T) {
	var calls atomic.Int32
	c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
	}, WithMaxRetryWait(10*time.Second))
	_, err := c.Changes.List(context.Background(), "acme", "api", nil)
	var e *Error
	if !errors.As(err, &e) || e.RetryAfter != 2*time.Minute {
		t.Fatalf("error inesperado: %v", err)
	}
	if calls.Load() != 1 || len(*waits) != 0 {
		t.Fatalf("peticiones %d, esperas %d; no debía reintentar", calls.Load(), len(*waits))
	}
}

func TestIfNoneMatchReturnsErrNotModified(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != `"v1"` {
			t.Errorf("If-None-Match = %q", r.Header.Get("If-None-Match"))
		}
		w.WriteHeader(http.StatusNotModified)
	})
	var resp Response
	_, err := c.Projects.Get(context.Background(), "acme", "api", WithIfNoneMatch(`"v1"`), WithResponse(&resp))
	if !errors.Is(err, ErrNotModified) {
		t.Fatalf("se esperaba ErrNotModified, llegó %v", err)
	}
	if resp.StatusCode != 304 {
		t.Fatalf("estado %d", resp.StatusCode)
	}
}

func TestETagReportedInResponse(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"abc"`)
		fmt.Fprint(w, `{"tip":7}`)
	})
	var resp Response
	if _, err := c.Projects.Trunk(context.Background(), "acme", "api", WithResponse(&resp)); err != nil {
		t.Fatal(err)
	}
	if resp.ETag != `"abc"` {
		t.Fatalf("ETag = %q", resp.ETag)
	}
}

func TestETagCacheServesStoredBodyOn304(t *testing.T) {
	var calls atomic.Int32
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			if r.Header.Get("If-None-Match") != "" {
				t.Errorf("la primera petición no debía llevar If-None-Match")
			}
			w.Header().Set("ETag", `"t7"`)
			fmt.Fprint(w, `{"tip":7,"status":"green"}`)
			return
		}
		if r.Header.Get("If-None-Match") != `"t7"` {
			t.Errorf("la segunda petición no revalidó: %q", r.Header.Get("If-None-Match"))
		}
		w.WriteHeader(http.StatusNotModified)
	}, WithETagCache())
	for i := 0; i < 2; i++ {
		tr, err := c.Projects.Trunk(context.Background(), "acme", "api")
		if err != nil {
			t.Fatalf("llamada %d: %v", i+1, err)
		}
		if tr.Tip != 7 || tr.Status != "green" {
			t.Fatalf("llamada %d: %+v", i+1, tr)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("peticiones %d, se esperaban 2", calls.Load())
	}
}

func TestRateLimitHeaders(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "600")
		w.Header().Set("X-RateLimit-Remaining", "599")
		w.Header().Set("X-RateLimit-Reset", "1800000000")
		fmt.Fprint(w, `{"tip":1}`)
	})
	var resp Response
	if _, err := c.Projects.Trunk(context.Background(), "acme", "api", WithResponse(&resp)); err != nil {
		t.Fatal(err)
	}
	limit, rem, reset, ok := resp.RateLimit()
	if !ok || limit != 600 || rem != 599 || reset.Unix() != 1800000000 {
		t.Fatalf("RateLimit() = %d %d %v %v", limit, rem, reset, ok)
	}
}

func TestPathParamsAreEscapedAndRequired(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v1/projects/a%2Fb/api" {
			t.Errorf("ruta sin escapar: %s", r.URL.EscapedPath())
		}
		fmt.Fprint(w, `{}`)
	})
	if _, err := c.Projects.Get(context.Background(), "a/b", "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Projects.Get(context.Background(), "", "api"); err == nil {
		t.Fatal("un parámetro de ruta vacío debía fallar antes de pedir nada")
	}
}
