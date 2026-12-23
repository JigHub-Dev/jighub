package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionOrganizaciones(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"total":1,"truncated":false,"organizations":[{"slug":"huerfana","members":2,"projects":1,"owners":[]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "organizaciones", "--sin-dueno")
	if code != salidaBien || vista != "GET /api/v1/instance/organizations?ownerless=true" || !strings.Contains(out, "huerfana miembros=2 proyectos=1 dueños=nadie") {
		t.Errorf("organizaciones: %d %q %q %s", code, vista, out, errs)
	}
}
