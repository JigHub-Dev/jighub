package jighub

// El servidor de mentira aplica la escritura y corta o pierde la respuesta: repetir a ciegas la aplicaría dos veces.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOutageNeverAppliesTwice(t *testing.T) {
	const (
		issues = "/api/v1/projects/acme/api/issues"
		merge  = "/api/v1/projects/acme/api/proposals/1/merge"
	)
	for _, tc := range []struct {
		name, method, path string
		steps              []string
		requests, applied  int
		says               string // «»: sale bien
	}{
		{"write applied and cut", http.MethodPost, merge, []string{"cut", "ok"}, 1, 1, "no se sabe si"},
		{"delete applied, proxy 502", http.MethodDelete, issues + "/1", []string{"proxy", "ok"}, 1, 1, "no se sabe si"},
		{"creation jighub doubts", http.MethodPost, issues, []string{"unsure", "ok"}, 1, 1, "503"},
		{"creation applied and cut", http.MethodPost, issues, []string{"cut", "ok"}, 2, 1, ""},
		{"creation applied, proxy 502", http.MethodPost, issues, []string{"proxy", "ok"}, 2, 1, ""},
		{"creation that never clears up", http.MethodPost, issues, []string{"cut", "proxy"}, 7, 1, "no se sabe si"},
		{"write not done", http.MethodPost, merge, []string{"not-done", "ok"}, 2, 1, ""},
		{"read through a restart", http.MethodGet, issues, []string{"proxy", "cut", "ok"}, 3, 0, ""},
		{"read that never comes back", http.MethodGet, issues, []string{"proxy"}, 7, 0, "no contesta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests, applied, keys := 0, 0, map[string]bool{}
			c, waits := newTest(t, func(w http.ResponseWriter, r *http.Request) {
				step := tc.steps[min(requests, len(tc.steps)-1)]
				requests++
				w.Header().Set("Connection", "close") // en una conexión reutilizada, Go repite solo un GET cortado
				if k := r.Header.Get("Idempotency-Key"); r.Method != http.MethodGet && step != "not-done" && (k == "" || !keys[k]) {
					applied++
					keys[k] = true
				}
				switch step {
				case "cut":
					panic(http.ErrAbortHandler)
				case "proxy":
					w.WriteHeader(http.StatusBadGateway)
					fmt.Fprint(w, "<html>Bad Gateway</html>")
				case "unsure":
					w.WriteHeader(http.StatusServiceUnavailable)
					fmt.Fprint(w, `{"error":{"code":"unavailable","applied":"unknown","retry":{"safe":false}}}`)
				case "not-done":
					w.Header().Set("Retry-After", "2")
					w.WriteHeader(http.StatusServiceUnavailable)
					fmt.Fprint(w, `{"error":{"code":"server_busy","applied":"no"}}`)
				default:
					fmt.Fprint(w, `{}`)
				}
			})
			err := c.do(context.Background(), tc.method, tc.path, nil, nil, nil, nil)
			if requests != tc.requests || applied != tc.applied {
				t.Errorf("peticiones %d, aplicado %d, esperas %v: %v", requests, applied, *waits, err)
			}
			if (tc.says == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.says)) {
				t.Errorf("error: %v", err)
			}
			var total time.Duration
			for _, d := range *waits {
				total += d
			}
			if total > 30*time.Second {
				t.Errorf("esperó %v", total)
			}
		})
	}
}

func TestOutageRefusedConnectionSendsNothing(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	c := New(srv.URL)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	err := c.do(context.Background(), http.MethodPost, "/api/v1/projects/acme/api/proposals/1/merge", nil, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "el servidor no contesta (puede") || errors.Unwrap(err) == nil {
		t.Fatalf("error: %v", err)
	}
	if fmt.Sprint(waits) != "[1s 2s 4s 8s 8s 7s]" {
		t.Fatalf("esperas %v", waits)
	}
}
