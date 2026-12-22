package obs

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHistogramCounterAndGaugeSet(t *testing.T) {
	r := NewRegistry()
	h := NewHistogram("x_seconds", "x", "op", []float64{0.01, 0.1})
	h.Observe("log", 5*time.Millisecond)
	h.Observe("log", 50*time.Millisecond)
	h.Observe("show", 2*time.Second)
	c := NewCounterVec("x_errors_total", "e", "op", "type")
	c.Inc("log", "NotFound")
	c.Inc("log", "NotFound")
	r.Register(h)
	r.Register(c)
	r.Register(GaugeSet{Name: "x_jobs", Help: "j", Samples: []Sample{{Labels: map[string]string{"queue": "a\"b", "state": "running"}, Value: 3}}})
	var b bytes.Buffer
	r.Write(&b, "v", nil)
	out := b.String()
	for _, want := range []string{
		`x_seconds_bucket{op="log",le="0.01"} 1`,
		`x_seconds_bucket{op="log",le="0.1"} 2`,
		`x_seconds_bucket{op="log",le="+Inf"} 2`,
		`x_seconds_count{op="log"} 2`,
		`x_seconds_bucket{op="show",le="+Inf"} 1`,
		`x_errors_total{op="log",type="NotFound"} 2`,
		`x_jobs{queue="a\"b",state="running"} 3`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

func TestHistogramWithoutLabelAndSeriesCap(t *testing.T) {
	h := NewHistogram("y_seconds", "y", "", []float64{1})
	h.Observe("ignorado", time.Millisecond)
	var b bytes.Buffer
	h.WriteMetrics(&b)
	if !strings.Contains(b.String(), `y_seconds_bucket{le="1"} 1`) || !strings.Contains(b.String(), "y_seconds_count 1") {
		t.Fatalf("sin etiqueta:\n%s", b.String())
	}
	l := NewHistogram("z", "z", "op", []float64{1})
	for i := 0; i < maxSeries+50; i++ {
		l.Observe(strings.Repeat("a", i+1), time.Millisecond)
	}
	if len(l.series) != maxSeries+1 || l.series["otro"] == nil {
		t.Fatalf("el tope de series no frena: %d", len(l.series))
	}
}

func TestRequestIDMiddlewareAndLogger(t *testing.T) {
	var seen string
	var logs bytes.Buffer
	log := NewLogger("json", &logs)
	h := WithRequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = RequestID(r.Context())
		log.InfoContext(r.Context(), "http")
	}))

	// Un identificador válido entrante se respeta.
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(RequestIDHeader, "abc-12345.xyz")
	h.ServeHTTP(w, r)
	if seen != "abc-12345.xyz" || w.Header().Get(RequestIDHeader) != "abc-12345.xyz" {
		t.Fatalf("debía respetar el entrante: %q %q", seen, w.Header().Get(RequestIDHeader))
	}
	if !strings.Contains(logs.String(), `"request_id":"abc-12345.xyz"`) {
		t.Fatalf("el registro no lleva el id: %s", logs.String())
	}

	// Uno inválido (corto, con comillas o con salto de línea) se cambia por uno nuevo de 32 caracteres.
	for _, bad := range []string{"corto", "con espacio y mas", "a\"b\"c\"d\"e\"f", strings.Repeat("a", 65), ""} {
		w = httptest.NewRecorder()
		r = httptest.NewRequest("GET", "/", nil)
		if bad != "" {
			r.Header.Set(RequestIDHeader, bad)
		}
		h.ServeHTTP(w, r)
		if got := w.Header().Get(RequestIDHeader); got == bad || len(got) != 32 || got != seen {
			t.Errorf("entrante %q: salió %q (visto %q)", bad, got, seen)
		}
	}
	if RequestID(context.Background()) != "" {
		t.Error("sin id en el contexto debe ser vacío")
	}
}
