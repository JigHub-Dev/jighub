package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «revision pedidas», «pedir» y «retirar» usan sus rutas; la nota ajena sale sin secuencias de control.
func TestRevisionPedida(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"review_requests":[{"id":"ab-1","reviewer":"beto","requested_by":"ana","note":"mira\u001b[2J esto"}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden []string
		pide  string
	}{
		{[]string{"pedidas", "o/p", "@3"}, "GET /api/v1/projects/o/p/changes/3/review-requests"},
		{[]string{"pedir", "o/p", "@3", "beto", "--nota", "mira"}, "POST /api/v1/projects/o/p/changes/3/review-requests"},
		{[]string{"retirar", "o/p", "ab-1"}, "DELETE /api/v1/projects/o/p/review-requests/ab-1"},
	} {
		code, out, errs := correr(dir, append([]string{"revision"}, c.orden...)...)
		if code != salidaBien || vista != c.pide || strings.Contains(out, "\x1b") {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	vista = ""
	if code, _, _ := correr(dir, "revision", "retirar", "o/p", "../merge"); code != salidaUso || vista != "" {
		t.Errorf("identificador raro: %d %q", code, vista)
	}
}
