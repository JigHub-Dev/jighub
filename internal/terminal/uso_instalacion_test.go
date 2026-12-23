package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionUso(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.URL.RequestURI()
		if r.URL.Query().Get("format") == "csv" {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte("account,state\nana,active\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"inactive_days":30,"people":{"total":3,"active":2,"inactive":1},"organizations":[{"slug":"acme","members":2,"projects":1,"total_bytes":10}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "instalacion", "uso", "--dias", "30")
	if code != salidaBien || vista != "/api/v1/instance/usage?inactive_days=30" || !strings.Contains(out, "acme miembros=2") {
		t.Errorf("uso: %d %q %q %s", code, vista, out, errs)
	}
	code, out, errs = correr(dir, "instalacion", "uso", "--csv", "cuentas")
	if code != salidaBien || vista != "/api/v1/instance/usage?format=csv&section=accounts" || !strings.Contains(out, "ana,active") {
		t.Errorf("csv: %d %q %q %s", code, vista, out, errs)
	}
	if code, _, _ = correr(dir, "instalacion", "uso", "--csv", "nada"); code == salidaBien {
		t.Error("una tabla que no existe no se pide")
	}
}
