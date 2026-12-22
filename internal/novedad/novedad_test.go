package novedad

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/dbtest"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		own, published string
		want           bool
	}{
		{"1396-r26", "1396-r27", true},
		{"1396-r26", "v1396@27", true},
		{"1396-r26", "1400-r1", true},
		{"1396-r26", "1396-r26", false},
		{"@1799", "1396-r26", false},
		{"1799", "1800", true},
		{"1.2.3", "1.10", true},
		{"1.2", "1.2.0", false},
		{"dev", "9.9.9", false},
		{"1.2.3", "pronto", false},
	} {
		if got := Newer(c.own, c.published); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.own, c.published, got)
		}
	}
}

func TestFetchSinDatosDeLaInstalacion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet || r.URL.RawQuery != "" || len(body) != 0 {
			t.Errorf("petición: %s %s con %d bytes", r.Method, r.URL, len(body))
		}
		for name := range r.Header {
			if name != "Accept-Encoding" {
				t.Errorf("cabecera de más: %s = %q", name, r.Header.Get(name))
			}
		}
		io.WriteString(w, `{"version": "1400-r1", "notas": "https://ejemplo.net/notas"}`)
	}))
	defer srv.Close()
	p, err := fetch(context.Background(), NewClient(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p != (Published{Version: "1400-r1", Notes: "https://ejemplo.net/notas"}) {
		t.Fatalf("%+v", p)
	}
}

func TestFetchRechaza(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"redirección": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/otro", http.StatusFound) },
		"error":       func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"enorme": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"version":"2","notas":"https://ejemplo.net","relleno":"`+strings.Repeat("a", maxBytes)+`"}`)
		},
		"enlace raro": func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"version":"2","notas":"javascript:alert(1)"}`)
		},
		"sin versión": func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"notas":"https://ejemplo.net"}`) },
	} {
		srv := httptest.NewServer(h)
		if p, err := fetch(context.Background(), NewClient(), srv.URL); err == nil {
			t.Errorf("%s: se aceptó %+v", name, p)
		}
		srv.Close()
	}
}

func TestCheckUnaVezAlDia(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		if asked == 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		io.WriteString(w, `{"version":"2.0","notas":"https://ejemplo.net/2"}`)
	}))
	defer srv.Close()
	check := func() error { return Check(ctx, pool, NewClient(), srv.URL) }
	tomorrow := func() {
		if _, err := pool.Exec(ctx, `UPDATE instance_settings SET updated_at = updated_at - interval '25 hours' WHERE key = $1`, attemptKey); err != nil {
			t.Fatal(err)
		}
	}

	if s, err := Read(ctx, pool); err != nil || !s.Checked.IsZero() {
		t.Fatalf("antes de consultar: %+v %v", s, err)
	}
	for range 2 {
		if err := check(); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Fatalf("se pidió %d veces el mismo día", asked)
	}
	tomorrow()
	if err := check(); err == nil {
		t.Fatal("un 502 no dio error")
	}
	if err := check(); err != nil || asked != 2 {
		t.Fatalf("tras fallar se repitió: %d %v", asked, err)
	}
	if s, err := Read(ctx, pool); err != nil || s.Version != "2.0" || s.Checked.IsZero() {
		t.Fatalf("tras fallar no queda lo anterior: %+v %v", s, err)
	}
}
