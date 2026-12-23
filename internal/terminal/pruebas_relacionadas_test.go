package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPruebasDe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/related-tests" || len(r.URL.Query()["path"]) != 2 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tests":[{"path":"a_test.go","why":"nombre","for":["a.go"]}],"untested":["b.go"]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "pruebas-de", "o/p", "a.go,b.go")
	if code != 0 || !strings.Contains(out, "a_test.go (nombre: a.go)") || !strings.Contains(out, "Sin pruebas halladas: b.go") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
}
