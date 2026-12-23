package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionDiscusion(t *testing.T) {
	var pide string
	estado := http.StatusCreated
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pide = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(estado)
		if estado >= 400 {
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"La abre una persona que mantiene."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"number":4,"url":"https://ejemplo/4"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "version", "discusion", "o/p", "v1")
	if code != 0 || !strings.Contains(out, "discusión 4") || pide != "POST /api/v1/projects/o/p/releases/v1/discussion" {
		t.Fatalf("abrir: %d %q %q %q", code, out, errs, pide)
	}
	estado = http.StatusForbidden
	if code, out, _ := correr(dir, "version", "discusion", "o/p", "v1"); code == 0 || strings.Contains(out, "Abierta") {
		t.Fatalf("sin permiso: %d %q", code, out)
	}
}
