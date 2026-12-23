package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «esperar llevada» sale con 0 cuando llegó a lo pedido y con 7, y el motivo en --json, cuando algo no entró.
func TestEsperarLlevada(t *testing.T) {
	for _, c := range []struct {
		nombre, contesta, dice string
		sale                   int
	}{
		{"llegó", `{"proposal":3,"merged_tx":5,"requests":[{"trunk":"v1","state":"done","as":9}]}`, "llegó a v1 (@9)", salidaBien},
		{"no entró", `{"proposal":3,"merged_tx":5,"requests":[{"trunk":"v1","state":"failed","reason":"choca"}]}`, `"reason": "carry_failed"`, salidaRechazo},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, c.contesta)
		}))
		args := []string{"esperar", "llevada", "o/p", "3"}
		if c.sale != salidaBien {
			args = append(args, "--json")
		}
		code, out, errs := correr(conSesion(t, srv.URL), args...)
		if code != c.sale || !strings.Contains(strings.ToLower(out+errs), strings.ToLower(c.dice)) {
			t.Errorf("%s: %d\n%s%s", c.nombre, code, out, errs)
		}
		srv.Close()
	}
}
