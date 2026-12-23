package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionAlertas(t *testing.T) {
	var vista, enviado string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		b, _ := io.ReadAll(r.Body)
		enviado = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"channels":["webhook"],"alerts":[{"key":"disco","name":"Disco","email":true,"webhook":false,"recipients":["ana"],"muted_until":"2026-12-24T10:00:00Z"}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "alertas")
	if code != salidaBien || vista != "GET /api/v1/instance/alerts" || !strings.Contains(out, "disco (Disco): correo a ana (silenciada hasta 2026-12-24T10:00:00Z)") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	code, _, errs = correr(dir, "instalacion", "alertas", "poner", "disco", "--correo", "no", "--silenciar", "4")
	if code != salidaBien || vista != "PUT /api/v1/instance/alerts/disco" || !strings.Contains(enviado, `"email":false`) || !strings.Contains(enviado, `"mute_hours":4`) {
		t.Errorf("poner: %d %q %q %s", code, vista, enviado, errs)
	}
	if code, _, errs = correr(dir, "instalacion", "alertas", "quitar", "disco"); code != salidaBien || vista != "DELETE /api/v1/instance/alerts/disco" {
		t.Errorf("quitar: %d %q %s", code, vista, errs)
	}
}
