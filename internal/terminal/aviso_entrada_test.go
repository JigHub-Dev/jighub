package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionAvisoEntrada(t *testing.T) {
	var vista, enviado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		b, _ := io.ReadAll(r.Body)
		enviado = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Solo personal autorizado."}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "aviso-entrada")
	if code != salidaBien || vista != "GET /api/v1/instance/signin-notice" || !strings.Contains(out, "Solo personal autorizado.") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	code, _, errs = correr(dir, "instalacion", "aviso-entrada", "poner", "Solo personal autorizado.")
	if code != salidaBien || vista != "PUT /api/v1/instance/signin-notice" || !strings.Contains(enviado, `"text":"Solo personal autorizado."`) {
		t.Errorf("poner: %d %q %q %s", code, vista, enviado, errs)
	}
	code, _, errs = correr(dir, "instalacion", "aviso-entrada", "quitar")
	if code != salidaBien || !strings.Contains(enviado, `"text":""`) {
		t.Errorf("quitar: %d %q %s", code, enviado, errs)
	}
}
