package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVigilarLista(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/release-watches" {
			t.Errorf("pidió %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"project":"acme/abierto","releases":true,"markers":["produccion"]}]}`)
	}))
	defer srv.Close()

	code, out, errs := correr(conSesion(t, srv.URL), "vigilar", "lista")
	if code != 0 || !strings.Contains(out, "acme/abierto  versiones, @produccion") {
		t.Fatalf("lista: %d %q %s", code, out, errs)
	}
}
