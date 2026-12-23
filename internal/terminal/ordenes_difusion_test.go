package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProyectoInsignias(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"public":true,"badges":[{"title":"Estado","markdown":"[![Estado](i.svg)](t)"}],"feeds":[{"title":"Versiones","url":"https://j.test/o/p/versiones.atom"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "proyecto", "insignias", "o/p")
	if code != 0 || !strings.Contains(out, "[![Estado](i.svg)](t)") || !strings.Contains(out, "/o/p/versiones.atom") {
		t.Fatalf("insignias: %d %s %s", code, out, errs)
	}
	if !strings.HasSuffix(pedido, "/projects/o/p/badges") {
		t.Errorf("pedido: %s", pedido)
	}
}
