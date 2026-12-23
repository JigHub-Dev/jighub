package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompararRuta(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"files":[{"path":"web/a.go","op":"modify","added":2,"removed":1},{"path":"website.md","op":"add","added":9}],"added":11,"removed":1}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "comparar", "o/p", "@1", "@3", "--ruta", "web")
	if code != 0 || strings.Contains(out, "website.md") || !strings.Contains(out, "1 archivos, +2 -1") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}
