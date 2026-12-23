package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEstadisticasCSV(t *testing.T) {
	var pedida string
	estado, respuesta := http.StatusOK, "tabla,nombre\nagente,ana\x1b[2J\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedida = r.URL.RequestURI()
		w.WriteHeader(estado)
		_, _ = io.WriteString(w, respuesta)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "estadisticas", "csv", "o/p", "--dias", "7")
	if code != 0 || !strings.Contains(out, "agente,ana") || strings.Contains(out, "\x1b") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if pedida != "/api/v1/projects/o/p/stats?days=7&format=csv" {
		t.Errorf("petición: %s", pedida)
	}
	estado, respuesta = http.StatusNotFound, `{"error":{"code":"not_found","message":"No existe ese proyecto o no tienes acceso."}}`
	if code, out, _ = correr(dir, "estadisticas", "csv", "o/p"); code == 0 || out != "" {
		t.Errorf("sin acceso: %d %q", code, out)
	}
}
