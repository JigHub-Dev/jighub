package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDocumentacionAtrasadaDesdeLaTerminal(t *testing.T) {
	var pedido string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":9,"stale":[{"kind":"wiki","page":"operar","changed":[{"path":"a.go","tx":8,"deleted":true}]}],"pages":1,"files":0}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "docs-atrasadas", "o/p", "--desde", "@7")
	if code != 0 || pedido != "/api/v1/projects/o/p/stale-docs?since=7" {
		t.Fatalf("%d %q %s", code, pedido, errs)
	}
	for _, quiero := range []string{"wiki operar", "a.go @8 (borrado o movido)"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %s", quiero, out)
		}
	}
}
