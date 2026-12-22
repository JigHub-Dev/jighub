package obs

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWriteAndObserve(t *testing.T) {
	r := NewRegistry()
	r.Observe("GET", 200, 30*time.Millisecond)
	r.Observe("GET", 503, 2*time.Second)
	var b bytes.Buffer
	r.Write(&b, "v1", []Gauge{{Name: "jighub_x", Help: "x", Value: 3}})
	out := b.String()
	for _, want := range []string{
		`jighub_build_info{version="v1"} 1`,
		`jighub_http_requests_total{method="GET",code="2xx"} 1`,
		`jighub_http_requests_total{method="GET",code="5xx"} 1`,
		`jighub_http_request_duration_seconds_bucket{le="0.05"} 1`,
		`jighub_http_request_duration_seconds_bucket{le="+Inf"} 2`,
		`jighub_http_request_duration_seconds_count 2`,
		"jighub_x 3",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}

func TestMetricsAllowed(t *testing.T) {
	r := httptest.NewRequest("GET", "/metrics", nil)
	r.RemoteAddr = "172.18.0.5:4000"
	if !MetricsAllowed(r, "") {
		t.Error("una red privada sin cabeceras de proxy debe poder leer")
	}
	r.Header.Set("X-Forwarded-For", "8.8.8.8")
	if MetricsAllowed(r, "") {
		t.Error("detrás de un proxy sin token no debe publicarse")
	}
	r.RemoteAddr = "8.8.8.8:1"
	r.Header.Del("X-Forwarded-For")
	if MetricsAllowed(r, "") {
		t.Error("una IP pública sin token no debe leer")
	}
	r.Header.Set("Authorization", "Bearer secreto")
	if !MetricsAllowed(r, "secreto") || MetricsAllowed(r, "otro") {
		t.Error("con token solo vale el token")
	}
}

func TestLoggerJSON(t *testing.T) {
	var b bytes.Buffer
	NewLogger("json", &b).Info("hola", "k", 1)
	if !strings.HasPrefix(b.String(), "{") || !strings.Contains(b.String(), `"msg":"hola"`) {
		t.Fatalf("no es JSON: %s", b.String())
	}
}

func TestObserveStreamSkipsHistogram(t *testing.T) {
	r := NewRegistry()
	r.ObserveStream("GET", 200)
	var b bytes.Buffer
	r.Write(&b, "v", nil)
	out := b.String()
	if !strings.Contains(out, `jighub_http_requests_total{method="GET",code="2xx"} 1`) || !strings.Contains(out, "jighub_http_request_duration_seconds_count 0") {
		t.Fatalf("un flujo cuenta como petición pero no como duración:\n%s", out)
	}
}
