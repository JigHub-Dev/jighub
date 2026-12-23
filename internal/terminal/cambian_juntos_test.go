package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCambiaCon(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/related-files" || r.URL.Query().Get("path") != "a.go" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"changes":4,"files":[{"path":"a_test.go","with":"a.go","together":3,"of":4}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "cambia-con", "o/p", "a.go")
	if code != 0 || !strings.Contains(out, "a_test.go (con a.go: 3 de 4)") || !strings.Contains(out, "4 cambios") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
}
