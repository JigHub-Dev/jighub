package web

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"jighub/internal/config"
	"jighub/internal/obs"
)

// metricValue lee de la salida de Prometheus el valor de la serie `line` (nombre con etiquetas, sin el valor).
func metricValue(t *testing.T, c obs.Collector, series string) uint64 {
	t.Helper()
	var b bytes.Buffer
	c.WriteMetrics(&b)
	for _, l := range strings.Split(b.String(), "\n") {
		if v, ok := strings.CutPrefix(l, series+" "); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
			if err != nil {
				t.Fatalf("valor de %s: %v", series, err)
			}
			return n
		}
	}
	t.Fatalf("no hay serie %s en:\n%s", series, b.String())
	return 0
}

// El 601.º request de una IP en un minuto recibe 429 y suma uno a jighub_rate_limited_total{limiter="global"}.
func TestGuardCountsGlobalRateLimit(t *testing.T) {
	s := testServer(config.Config{})
	h := s.guard(http.HandlerFunc(ok200))
	const serie = `jighub_rate_limited_total{limiter="global"}`
	antes := metricValue(t, obs.RateLimited, serie)
	for i := 1; i <= globalRatePerMinute; i++ {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req("GET", "/proyectos", "203.0.113.77:1", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("petición %d: %d", i, w.Code)
		}
	}
	if got := metricValue(t, obs.RateLimited, serie); got != antes {
		t.Fatalf("las %d primeras no se rechazan, pero el contador pasó de %d a %d", globalRatePerMinute, antes, got)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req("GET", "/proyectos", "203.0.113.77:1", nil))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("la %d.ª debe dar 429: %d", globalRatePerMinute+1, w.Code)
	}
	if got := metricValue(t, obs.RateLimited, serie); got != antes+1 {
		t.Fatalf("el 429 debe sumar uno: %d -> %d", antes, got)
	}
}

// Un limitador con nombre cuenta sus rechazos bajo ese nombre; uno sin nombre no cuenta.
func TestNamedLimiterCountsDenials(t *testing.T) {
	const serie = `jighub_rate_limited_total{limiter="ceremonias"}`
	antes := metricValue(t, obs.RateLimited, serie)
	l := newLimiter(2, time.Minute).named(obs.LimiterCeremonias)
	for i := 0; i < 2; i++ {
		if !l.allow("ip") {
			t.Fatalf("intento %d debía pasar", i+1)
		}
	}
	if l.allow("ip") || l.allow("ip") {
		t.Fatal("el tercero y el cuarto deben rechazarse")
	}
	if got := metricValue(t, obs.RateLimited, serie); got != antes+2 {
		t.Fatalf("dos rechazos deben sumar dos: %d -> %d", antes, got)
	}
	anon := newLimiter(1, time.Minute)
	anon.allow("ip")
	anon.allow("ip")
	if got := metricValue(t, obs.RateLimited, serie); got != antes+2 {
		t.Fatalf("un limitador sin nombre no cuenta: %d -> %d", antes, got)
	}
}

// Un cuerpo declarado mayor que el tope da 413 y suma uno a jighub_body_too_large_total.
func TestGuardCountsBodyTooLarge(t *testing.T) {
	s := testServer(config.Config{})
	h := s.guardWith(http.HandlerFunc(ok200), newWindowLimiter(1000, time.Minute))
	antes := metricValue(t, obs.BodyTooLarge, "jighub_body_too_large_total")
	post := func(size int) int {
		r := httptest.NewRequest("POST", "https://jighub.test/avisos/guardar", io.LimitReader(zeros{}, int64(size)))
		r.ContentLength = int64(size) // declarado: el guard lo rechaza sin leerlo
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := post(100 << 10); c != http.StatusOK {
		t.Fatalf("100 KiB: %d", c)
	}
	if got := metricValue(t, obs.BodyTooLarge, "jighub_body_too_large_total"); got != antes {
		t.Fatalf("un cuerpo que cabe no cuenta: %d -> %d", antes, got)
	}
	if c := post(300 << 10); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("300 KiB: %d", c)
	}
	if got := metricValue(t, obs.BodyTooLarge, "jighub_body_too_large_total"); got != antes+1 {
		t.Fatalf("el 413 debe sumar uno: %d -> %d", antes, got)
	}
}
