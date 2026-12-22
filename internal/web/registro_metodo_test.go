package web

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/obs"
)

// Un método inventado no llega ni al registro de la petición ni a las métricas: queda como «otro».
func TestRequestLogReducesMethod(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(obs.NewLogger("json", &logs))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := (&Server{}).logging(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	req := httptest.NewRequest("GET", "/x", nil)
	req.Method = "INVENTADO" + strings.Repeat("Q", 4<<10)
	h.ServeHTTP(httptest.NewRecorder(), req)

	if !strings.Contains(logs.String(), `"método":"otro"`) || strings.Contains(logs.String(), "INVENTADO") {
		t.Fatalf("registro: %.200s", logs.String())
	}
	var metrics bytes.Buffer
	obs.Default.Write(&metrics, "v", nil)
	if strings.Contains(metrics.String(), "INVENTADO") || !strings.Contains(metrics.String(), `method="otro",code="4xx"`) {
		t.Fatal("las métricas llevan el método inventado o no cuentan «otro»")
	}
}
