package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/batch" || len(r.URL.Query()["get"]) != 2 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":[{"get":"/user","status":200,"body":{"handle":"ana"}},{"get":"/projects/o/p/card","status":404,"body":{"error":{"code":"not_found"}}}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "lote", "/user", "/projects/o/p/card")
	if code != 0 || !strings.Contains(out, "== /user  (200)") || !strings.Contains(out, `"handle":"ana"`) || !strings.Contains(out, "(404)") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
}
