package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Solo se pide lo de la propia cuenta.
func TestUsoAPI(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"days":7,"since":"2026-12-16","data":[{"kind":"token","name":"portátil","requests":3,"errors":1,"routes":[{"route":"GET /api/v1/user","requests":3}]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "uso", "api", "--dias", "7")
	if code != salidaBien || vista != "GET /api/v1/user/usage?days=7" || !strings.Contains(out, "token portátil: 3 peticiones, 1 errores") {
		t.Errorf("uso: %d %q %q %s", code, vista, out, errs)
	}
}
