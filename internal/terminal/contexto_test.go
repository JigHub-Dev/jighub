package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContextoDeUnaTarea(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/context" || r.URL.Query().Get("q") != "cobrar falla" || r.URL.Query().Get("max_bytes") != "8000" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":4,"files":[{"path":"a.go","why":["define Cobrar"],"last_change":{"tx":3,"agent":"x","motive":"crea"},"definitions":[{"name":"Cobrar","kind":"func","line":2,"sig":"func Cobrar()"}]}],"tests":[{"path":"a_test.go","why":"nombre"}],"truncated":true}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "contexto", "o/p", "cobrar falla", "--bytes", "8000")
	if code != 0 || !strings.Contains(out, "a.go  (define Cobrar)") || !strings.Contains(out, "2: func Cobrar()") || !strings.Contains(out, "prueba: a_test.go") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
}
