package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Confirmar y que no entre ninguno no puede salir con 0, ni escribiendo --json.
func TestRevertirSinNadaEntradoSaleConError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"changes":[{"tx":12,"state":"failed","reason":"pídeselo a @ana"}],"reverted":0,"pending":0,"not_reverted":1}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, mas := range [][]string{nil, {"--json"}} {
		args := append([]string{"revertir", "o/p", "@12", "--confirmar", "--motivo", "rompe", "--visto", "abc"}, mas...)
		code, out, errs := correr(dir, args...)
		if code != salidaRechazo || !strings.Contains(out, "pídeselo a @ana") || !strings.Contains(errs, "No se revirtió nada") {
			t.Errorf("%v: %d %q %q", mas, code, out, errs)
		}
	}
}
