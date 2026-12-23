package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionIntegridad(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":false,"complete":true,"groups":[{"key":"package_files","name":"Archivos de paquetes","total":2,"good":1,"bad":1,"warnings":0,"remedy":"Repón la carpeta.","problems":[{"id":"abc","problem":"missing"}]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "integridad")
	if code != salidaBien || vista != "GET /api/v1/instance/integrity" || !strings.Contains(out, "missing abc") || !strings.Contains(out, "Faltan cosas") {
		t.Errorf("integridad: %d %q %q %s", code, vista, out, errs)
	}
}

func TestInstalacionIntegridadEnSegundoPlano(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"started":true,"running":true}`)
			return
		}
		_, _ = io.WriteString(w, `{"running":false,"finished_at":null,"report":null}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "instalacion", "integridad", "--fondo")
	if code != salidaBien || vista != "POST /api/v1/instance/integrity" || !strings.Contains(out, "en marcha") {
		t.Errorf("fondo: %d %q %q %s", code, vista, out, errs)
	}
	code, out, errs = correr(dir, "instalacion", "integridad", "--ultima")
	if code != salidaBien || vista != "GET /api/v1/instance/integrity/last" || !strings.Contains(out, "Todavía no terminó") {
		t.Errorf("última: %d %q %q %s", code, vista, out, errs)
	}
	if code, _, _ = correr(dir, "instalacion", "integridad", "--fondo", "--ultima"); code != salidaUso {
		t.Errorf("las dos: %d", code)
	}
}
