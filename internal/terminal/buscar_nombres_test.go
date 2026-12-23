package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuscarNombresEnTodos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/files" || r.URL.Query().Get("q") != "Dockerfile" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"projects":[{"org":"o","project":"p","tx":3,"total":2,"files":[{"path":"Dockerfile"}]}],"unsearched":[],"searched":1}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar", "Dockerfile", "--nombres")
	if code != 0 || !strings.Contains(out, "o/p (@3)") || !strings.Contains(out, "1 más") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	if code, _, _ := correr(conSesion(t, srv.URL), "buscar", "x", "--nombres", "--regex"); code == 0 {
		t.Error("--nombres con --regex debe fallar")
	}
}
