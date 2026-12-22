package jigd_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"jighub/internal/jigd"
)

// limitado contesta 429 a las primeras `refused` peticiones de op y después que sí.
func limitado(op, retryAfter string, refused int) func(*netServer, *http.ServeMux) {
	return func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/"+op, func(w http.ResponseWriter, r *http.Request) {
			var req struct{ ID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			s.mu.Lock()
			s.hits[op]++
			n := s.hits[op]
			s.mu.Unlock()
			if n <= refused {
				w.Header().Set("Retry-After", retryAfter)
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"Busy","message":"tope de la identidad"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
		})
	}
}

func TestLimitedReadWaitsAndRetries(t *testing.T) {
	c, _, s := newNet(t, limitado("log", "1", 1))
	start := time.Now()
	if err := c.Call(context.Background(), "log", nil, nil); err != nil {
		t.Fatal(err)
	}
	if s.hits["log"] != 2 || time.Since(start) < time.Second {
		t.Fatalf("intentos %d en %v", s.hits["log"], time.Since(start))
	}
}

func TestLimitedCapsAnAbsurdRetryAfter(t *testing.T) {
	after, limited := jigd.Limited(&jigd.Error{Code: "Busy", Limited: true, RetryAfter: 1000 * time.Hour})
	if !limited || after != 5*time.Minute {
		t.Fatalf("limited=%v after=%v", limited, after)
	}
}

// Si jig pide más espera de la que aguanta una página, no se reintenta y el error lo dice.
func TestLimitedGivesUpAndSaysSo(t *testing.T) {
	c, _, s := newNet(t, limitado("log", "120", 100))
	err := c.Call(context.Background(), "log", nil, nil)
	after, limited := jigd.Limited(err)
	if !limited || after != 2*time.Minute || s.hits["log"] != 1 {
		t.Fatalf("limited=%v after=%v intentos=%d err=%v", limited, after, s.hits["log"], err)
	}
}

// El `TooBusy` de jig garantiza que no hizo nada: hasta una escritura sin dedupe se repite, con el mismo `id`.
func TestTooBusyRepeatsWritesWithTheSameID(t *testing.T) {
	var ids []string
	c, _, _ := newNet(t, func(s *netServer, m *http.ServeMux) {
		m.HandleFunc("POST /v1/approve", func(w http.ResponseWriter, r *http.Request) {
			var req struct{ ID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			s.mu.Lock()
			ids = append(ids, req.ID)
			n := len(ids)
			s.mu.Unlock()
			if n == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"TooBusy","message":"tope","details":{"reason":"identity_requests","retry_after_s":1}}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
		})
	})
	start := time.Now()
	if err := c.Call(jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"}), "approve", map[string]any{"project": "pagos"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] == "" || ids[0] != ids[1] || time.Since(start) < time.Second {
		t.Fatalf("ids %q en %v", ids, time.Since(start))
	}
}

// Un 429 sin esa garantía (un proxy delante) no repite una escritura que jig no reconoce por su id.
func TestLimitedWriteIsNotRepeated(t *testing.T) {
	c, _, s := newNet(t, limitado("approve", "1", 1))
	err := c.Call(jigd.WithIdentity(context.Background(), jigd.Identity{Handle: "ana"}), "approve", map[string]any{"project": "pagos"}, nil)
	if _, limited := jigd.Limited(err); !limited || s.hits["approve"] != 1 {
		t.Fatalf("intentos=%d err=%v", s.hits["approve"], err)
	}
}
