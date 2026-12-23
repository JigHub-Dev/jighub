package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssueDeshacerConversion(t *testing.T) {
	var pide string
	estado := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pide = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(estado)
		if estado >= 400 {
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Convertir lo hace quien mantiene el proyecto."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"discussion":3,"reopened":true}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "issue", "deshacer-conversion", "o/p", "4")
	if code != 0 || !strings.Contains(out, "quedó abierto") || pide != "DELETE /api/v1/projects/o/p/issues/4/convert" {
		t.Fatalf("deshacer: %d %q %q %q", code, out, errs, pide)
	}
	estado = http.StatusForbidden
	if code, out, _ := correr(dir, "issue", "deshacer-conversion", "o/p", "4"); code == 0 || strings.Contains(out, "deshecha") {
		t.Fatalf("sin permiso: %d %q", code, out)
	}
}
