package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionMedicion(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		if r.URL.Query().Get("format") == "csv" {
			w.Header().Set("Content-Type", "text/csv")
			_, _ = io.WriteString(w, "month,complete,organization\n2027-01,true,acme\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"month":"2027-01","complete":true,"organizations":[{"organization":"acme","plan":"equipo","days_measured":31,"task_runs":12}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "medicion", "--mes", "2027-01")
	if code != salidaBien || vista != "GET /api/v1/instance/metering?month=2027-01" || !strings.Contains(out, "acme plan=equipo dias=31") || !strings.Contains(out, "ejecuciones=12") {
		t.Errorf("medicion: %d %q %q %s", code, vista, out, errs)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "instalacion", "medicion", "--csv", "si")
	if code != salidaBien || vista != "GET /api/v1/instance/metering?format=csv" || !strings.Contains(out, "2027-01,true,acme") {
		t.Errorf("csv: %d %q %q %s", code, vista, out, errs)
	}
}
