package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// En la lista de revisiones, `reviewer` es el nombre de la cuenta, no un objeto.
func TestRevisionesLeeLaRespuestaDeLaAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"r1","state":"concern","reviewer":"ana","body":"falta el caso vacío","open":true}],"next_cursor":null}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "revisiones", "o/p", "@1")
	if code != 0 || !strings.Contains(out, "@ana") || !strings.Contains(out, "falta el caso vacío") {
		t.Errorf("%d %s %s", code, out, errs)
	}
}
