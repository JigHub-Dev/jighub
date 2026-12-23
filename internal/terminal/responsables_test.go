package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuienRevisa(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"has_codeowners":true,"owners":[{"user":"ana"},{"user":"acme/web"}],"pattern":"docs/","line":2,"zones":["pagos"]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "quien-revisa", "o/p", "docs/a.md")
	if code != 0 || !strings.Contains(out, "@ana @acme/web") || !strings.Contains(out, "línea 2: docs/") || !strings.Contains(out, "Zona protegida: pagos") {
		t.Fatalf("quien-revisa: %d %s %s", code, out, errs)
	}
	if !strings.Contains(pedido, "/projects/o/p/path-owners?path=docs%2Fa.md") {
		t.Errorf("pedido: %s", pedido)
	}
}
