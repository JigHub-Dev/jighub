package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionLimites(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"limits":[{"key":"web","per_minute":900,"configured":600,"override":900},{"key":"mcp","per_minute":0,"configured":0}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "limites")
	if code != salidaBien || vista != "GET /api/v1/instance/limits" || !strings.Contains(out, "web: 900 por minuto (puesto") || !strings.Contains(out, "mcp: sin tope") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	if code, _, errs = correr(dir, "instalacion", "limites", "poner", "web", "900"); code != salidaBien || vista != "PUT /api/v1/instance/limits/web" {
		t.Errorf("poner: %d %q %s", code, vista, errs)
	}
	if code, _, errs = correr(dir, "instalacion", "limites", "quitar", "web"); code != salidaBien || vista != "DELETE /api/v1/instance/limits/web" {
		t.Errorf("quitar: %d %q %s", code, vista, errs)
	}
}
