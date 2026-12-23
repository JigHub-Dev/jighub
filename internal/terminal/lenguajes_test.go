package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLenguajes(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":4,"languages":[{"name":"Go","files":3,"percent":80.5}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "lenguajes", "o/p", "--ruta", "web")
	if code != 0 || !strings.Contains(out, "80.5 %  Go (3 archivos)") {
		t.Fatalf("lenguajes: %d %s %s", code, out, errs)
	}
	if !strings.Contains(pedido, "/projects/o/p/languages?path=web") {
		t.Errorf("pedido: %s", pedido)
	}
}
