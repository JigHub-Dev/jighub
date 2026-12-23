package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionRegistro(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"effective":"closed","configured":"open","closed_by_admin":"closed","admin_blocked_domains":["malo.example"],"accounts":3}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "registro")
	if code != salidaBien || vista != "GET /api/v1/instance/registration" || !strings.Contains(out, "Registro: closed (configuración: open)") || !strings.Contains(out, "malo.example") {
		t.Errorf("registro: %d %q %q %s", code, vista, out, errs)
	}
}

func TestInstalacionRegistroPoner(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"effective":"closed","configured":"open","closed_by_admin":"closed","admin_domains":["empresa.example"]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "registro", "poner", "--modo", "cerrado", "--dominios", "empresa.example,otra.example", "--bloqueados", "ninguno")
	if code != salidaBien || vista != "PUT /api/v1/instance/registration" || !strings.Contains(out, "empresa.example") {
		t.Errorf("poner: %d %q %q %s", code, vista, out, errs)
	}
	for _, parte := range []string{`"closed_by_admin":"closed"`, `"admin_domains":["empresa.example","otra.example"]`, `"admin_blocked_domains":[]`} {
		if !strings.Contains(cuerpo, parte) {
			t.Errorf("falta %s en %s", parte, cuerpo)
		}
	}
	if code, _, _ := correr(conSesion(t, srv.URL), "instalacion", "registro", "poner"); code != salidaUso {
		t.Errorf("sin nada: %d", code)
	}
}
