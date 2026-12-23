package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionSiguiente(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.Method+" "+r.URL.RequestURI())
		_, _ = io.WriteString(w, `{"tag":"v1.3.0","why":"Entraron novedades.","deciding":[{"tx":3,"proposal":2,"title":"Pantalla","labels":["mejora"]}],"deciding_total":1,"warnings":["Ojo."]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "version", "siguiente", "o/p", "--tronco", "v1", "--cambio", "@3")
	if code != 0 {
		t.Fatalf("siguiente: %d %s", code, errs)
	}
	for _, quiero := range []string{"v1.3.0", "Entraron novedades.", "Aviso: Ojo.", "@3 (propuesta #2) Pantalla [mejora]"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %q", quiero, out)
		}
	}
	if code, out, errs = correr(dir, "version", "siguiente", "o/p", "--json"); code != 0 || !strings.Contains(out, `"tag"`) {
		t.Fatalf("json: %d %s %s", code, out, errs)
	}
	if len(pedidas) != 2 || !strings.HasPrefix(pedidas[0], "GET ") || !strings.HasSuffix(pedidas[0], "/o/p/next-release?trunk=v1&tx=3") {
		t.Fatalf("pedidas: %v", pedidas)
	}
}
