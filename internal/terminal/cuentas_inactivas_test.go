package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionInactivas(t *testing.T) {
	var vista, enviado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		enviado = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"days":180,"auto_days":0,"accounts":[{"handle":"ana","kept":"admin"}],"disabled":["beto"],"kept":[],"failed":[]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "inactivas", "--dias", "180")
	if code != salidaBien || vista != "GET /api/v1/instance/inactive-accounts?days=180" || !strings.Contains(out, "ana última=nunca se queda: admin") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	code, out, errs = correr(dir, "instalacion", "inactivas", "desactivar", "--dias", "180", "--cuentas", "@beto")
	if code != salidaBien || vista != "POST /api/v1/instance/inactive-accounts/disable" || !strings.Contains(enviado, `"handles":["beto"]`) || !strings.Contains(out, "Desactivadas: 1 beto") {
		t.Errorf("desactivar: %d %q %q %q %s", code, vista, enviado, out, errs)
	}
	if code, _, _ = correr(dir, "instalacion", "inactivas", "desactivar"); code == salidaBien {
		t.Error("sin --dias no se desactiva nada")
	}
}
