package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProyectoPrimerosPasos(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"where":"server","steps":[{"title":"Pide una carpeta","command":"jig start \"x\" --project demo\u001b[31m"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "proyecto", "primeros-pasos", "o/p")
	if code != 0 || vista != "GET /api/v1/projects/o/p/first-steps" || !strings.Contains(out, `jig start "x" --project demo`) || strings.Contains(out, "\x1b") {
		t.Fatalf("%d %q %q %q", code, vista, out, errs)
	}
}
