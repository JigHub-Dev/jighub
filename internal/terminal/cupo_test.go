package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCupo(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"resources":{"core":{"limit":600,"remaining":598,"reset":1800000000},"agent":{"limit":0}}}`)
	}))
	defer srv.Close()

	code, out, errs := correr(conSesion(t, srv.URL), "cupo")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if pedido != "GET /api/v1/rate_limit" || !strings.Contains(out, "quedan 598 de 600") {
		t.Errorf("pidió %s: %q", pedido, out)
	}
}
