package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProyectoContribuyentes(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"days":0,"people":[{"handle":"ana","does":["cambios"],"new":true}],`+
			`"agents":[{"handle":"bot","responsible":"ana","responsible_kind":"user","does":["revisiones"]}],"unnamed":2}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "proyecto", "contribuyentes", "o/p", "--dias", "0")
	if code != 0 || !strings.Contains(out, "primera vez") || !strings.Contains(out, "bot (de ana)") || !strings.Contains(out, "no publican su perfil: 2") {
		t.Fatalf("contribuyentes: %d %s %s", code, out, errs)
	}
	if !strings.Contains(pedido, "/projects/o/p/contributors?days=0") {
		t.Errorf("pedido: %s", pedido)
	}
}
