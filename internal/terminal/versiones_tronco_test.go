package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionDesdeUnTronco(t *testing.T) {
	var pedidos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedidos = append(pedidos, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag":"v1.0.1","state":"published","tx":3,"trunk":"v1","url":"https://hub.test/v1.0.1"}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "version", "crear", "acme/app", "v1.0.1", "--tronco", "v1", "--cambio", "@3", "--publicar")
	if code != 0 || !strings.Contains(out, "v1@3") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	for _, want := range []string{"POST /api/v1/projects/acme/app/releases ", `"trunk":"v1"`, `"tx":3`} {
		if !strings.Contains(pedidos[0], want) {
			t.Errorf("falta %s: %s", want, pedidos[0])
		}
	}
	if code, _, _ := correr(dir, "version", "editar", "acme/app", "v1.0.1", "--ultima"); code != 0 || !strings.Contains(pedidos[1], `"latest":true`) {
		t.Fatalf("fijar: %v", pedidos)
	}
	if code, _, _ := correr(dir, "version", "editar", "acme/app", "v1.0.1", "--no-ultima"); code != 0 || !strings.Contains(pedidos[2], `"latest":false`) {
		t.Fatalf("dejar de fijar: %v", pedidos)
	}
	// Sin publicar no hay nada que fijar, y no se pide nada.
	if code, _, _ := correr(dir, "version", "crear", "acme/app", "v1.0.2", "--ultima"); code == 0 || len(pedidos) != 3 {
		t.Fatalf("--ultima sin --publicar: %d %v", code, pedidos)
	}
}
