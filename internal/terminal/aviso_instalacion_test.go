package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionAviso(t *testing.T) {
	var vista, enviado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vista, enviado = r.Method+" "+r.URL.RequestURI(), string(cuerpo)
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Obras el viernes","starts_at":"2030-03-01T10:00:00Z","ends_at":"2030-03-02T10:00:00Z","active":true}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "aviso")
	if code != salidaBien || vista != "GET /api/v1/instance/announcement" || !strings.Contains(out, "Obras el viernes") || !strings.Contains(out, "A la vista") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	code, out, errs = correr(dir, "instalacion", "aviso", "--texto", "Obras el viernes", "--horas", "24")
	if code != salidaBien || vista != "PUT /api/v1/instance/announcement" || !strings.Contains(enviado, `"hours":24`) {
		t.Errorf("poner: %d %q %q %q %s", code, vista, enviado, out, errs)
	}
	code, out, errs = correr(dir, "instalacion", "aviso", "--quitar")
	if code != salidaBien || vista != "DELETE /api/v1/instance/announcement" || !strings.Contains(out, "Aviso quitado") {
		t.Errorf("quitar: %d %q %q %s", code, vista, out, errs)
	}
	vista = ""
	if code, _, _ = correr(dir, "instalacion", "aviso", "--horas", "2"); code != salidaUso || vista != "" {
		t.Errorf("horas sin texto: %d %q", code, vista)
	}
	if code, _, _ = correr(dir, "instalacion", "aviso", "--texto", "x", "--hasta", "mañana"); code != salidaUso || vista != "" {
		t.Errorf("fecha mala: %d %q", code, vista)
	}
}
