package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPropuestaDeshacer(t *testing.T) {
	var pide string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		pide = r.Method + " " + r.URL.Path + " " + string(b)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"number":9,"url":"https://hub.example.com/o/p/propuestas/9"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "propuesta", "deshacer", "o/p", "4", "--motivo", "rompía la portada")
	if code != 0 || !strings.Contains(out, "#9") || !strings.Contains(out, "/o/p/propuestas/9") || !strings.Contains(out, "esperar propuesta o/p 9") || pide != `POST /api/v1/projects/o/p/proposals/4/revert {"reason":"rompía la portada"}` {
		t.Fatalf("deshacer: %d %q %q %q", code, out, errs, pide)
	}
}
