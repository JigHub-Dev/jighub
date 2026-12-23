package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionSoporte(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"filename":"jighub-soporte-2026-01-02.txt","report":"jighub v1\n\n== Comprobaciones\nBIEN   Disco: 20.0 GB libres\n"}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "soporte")
	if code != salidaBien || vista != "GET /api/v1/instance/support" || !strings.Contains(out, "== Comprobaciones\nBIEN   Disco") {
		t.Errorf("soporte: %d %q %q %s", code, vista, out, errs)
	}
}
