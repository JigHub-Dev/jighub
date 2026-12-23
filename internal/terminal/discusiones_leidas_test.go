package terminal

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscusionesLeidasPorTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	if code, _, errs := correr(conSesion(t, srv.URL), "discusion", "leidas", "a/b"); code != 0 {
		t.Fatalf("discusion leidas: %d %s", code, errs)
	}
	if len(pedido) != 1 || pedido[0] != "POST /api/v1/projects/a/b/discussions/visit-all" {
		t.Errorf("pidió %v", pedido)
	}
}
