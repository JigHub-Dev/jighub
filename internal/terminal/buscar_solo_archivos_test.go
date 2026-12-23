package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuscarSoloArchivos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"matches":3,"projects":[{"org":"o","project":"p","tx":2,"files":[{"path":"a.go","matches":3,"lines":[{"line":1,"text":"secreto","match":true}]}]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar", "x", "--solo-archivos")
	if code != 0 || !strings.Contains(out, "a.go (3)") || strings.Contains(out, "a.go:1") {
		t.Fatalf("buscar: %d %s %s", code, out, errs)
	}
}
