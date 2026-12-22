package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuscarDesdeLaTerminal(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"projects":[{"org":"o","project":"p","tx":7,"files":[{"path":"a.go","lines":[{"line":3,"text":"\tfunc x()","match":true},{"line":4,"text":"contexto"}]}]}],"unsearched":[],"matches":1}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "buscar", "func x", "--palabra")
	if code != 0 || !strings.Contains(out, "a.go:3: func x()") || strings.Contains(out, "contexto") {
		t.Fatalf("buscar: %d %s %s", code, out, errs)
	}
	if !strings.Contains(pedido, "q=func+x") || !strings.Contains(pedido, "word=true") {
		t.Errorf("pedido: %s", pedido)
	}
}
