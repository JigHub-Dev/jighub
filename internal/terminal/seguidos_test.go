package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSeguidosActividad(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"type":"new_project","project":"a/b","topic":"go","at":"2026-12-22T10:00:00Z"}],"next_cursor":null}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	if code, out, errs := correr(dir, "seguidos", "--de", "seguidos", "--tipo", "agente"); code != 0 || !strings.Contains(out, "proyecto nuevo del tema go") {
		t.Fatalf("seguidos: %d %s %s", code, out, errs)
	}
	if len(pedido) != 1 || !strings.HasPrefix(pedido[0], "GET /api/v1/user/activity?") || !strings.Contains(pedido[0], "source=followed") || !strings.Contains(pedido[0], "kind=agent") {
		t.Errorf("pidió: %v", pedido)
	}
	if code, _, _ := correr(dir, "seguidos", "--de", "nada"); code == 0 {
		t.Error("--de desconocido debe fallar")
	}
}
