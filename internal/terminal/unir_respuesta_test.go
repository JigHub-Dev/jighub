package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Al unir, `pending_approval` llega como sí o no, y la aprobación que retiene viene dentro de `proposal`.
func TestUnirLeeLaRespuestaDeLaAPI(t *testing.T) {
	for respuesta, quiere := range map[string]string{
		`{"proposal":{"number":1,"state":"merged","merged_tx":2},"tx":2,"pending_approval":false,"fixes":[]}`:        "Unida en @2.",
		`{"proposal":{"number":1,"state":"open","pending_approval":"A3"},"tx":0,"pending_approval":true,"fixes":[]}`: "espera la aprobación A3.",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, respuesta) }))
		code, out, errs := correr(conSesion(t, srv.URL), "propuesta", "unir", "o/p", "1", "--version", "1")
		srv.Close()
		if code != 0 || !strings.Contains(out, quiere) {
			t.Errorf("%s: %d %s %s", quiere, code, out, errs)
		}
	}
}
