package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «esperar marcador» y «esperar version» salen con 0 cuando ya pasó y con 7, con el motivo en --json, si no va a pasar.
func TestEsperarMarcadorYVersion(t *testing.T) {
	for _, c := range []struct {
		args           []string
		contesta, dice string
		sale           int
	}{
		{[]string{"esperar", "marcador", "o/p", "produccion", "--desde", "@5"}, `{"name":"produccion","kind":"moving","tx":8}`, "de @5 a @8", salidaBien},
		{[]string{"esperar", "marcador", "o/p", "v1", "--json"}, `{"name":"v1","kind":"fixed","tx":5}`, `"reason": "fixed_marker"`, salidaRechazo},
		{[]string{"esperar", "version", "o/p", "v2"}, `{"tag":"v2","state":"published"}`, "están listos", salidaBien},
		{[]string{"esperar", "version", "o/p", "v2", "--json"}, `{"tag":"v2","state":"draft","publish_error":"sin permiso"}`, `"reason": "publish_failed"`, salidaRechazo},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, c.contesta)
		}))
		code, out, errs := correr(conSesion(t, srv.URL), c.args...)
		if code != c.sale || !strings.Contains(out+errs, c.dice) {
			t.Errorf("%v: %d\n%s%s", c.args, code, out, errs)
		}
		srv.Close()
	}
}
