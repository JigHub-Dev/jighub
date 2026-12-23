package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTemasVerSeguirYDejar(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[{"topic":"go","projects":3,"organizations":2,"moving":1}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"topic":"go","following":true}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	if code, out, errs := correr(dir, "temas"); code != 0 || !strings.Contains(out, "go") || !strings.Contains(out, "organizaciones: 2") {
		t.Fatalf("temas: %d %s %s", code, out, errs)
	}
	for _, args := range [][]string{{"temas", "seguidos"}, {"tema", "seguir", "go"}, {"tema", "dejar", "Go"}} {
		if code, _, errs := correr(dir, args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	want := []string{"GET /api/v1/topics", "GET /api/v1/user/topics", "PUT /api/v1/user/topics/go", "DELETE /api/v1/user/topics/go"}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}
