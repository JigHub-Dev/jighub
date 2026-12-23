package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCambioDonde(t *testing.T) {
	var pide string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pide = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tx":7,"first":{"tag":"v1.4-rc1"},"stable":{"tag":"v1.4"},"trunks":[{"trunk":"v1","has":false}],"environments":[{"environment":"produccion"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "cambio", "donde", "o/p", "@7")
	if code != 0 || pide != "GET /api/v1/projects/o/p/changes/7/releases" {
		t.Fatalf("%d %q %q", code, errs, pide)
	}
	for _, sale := range []string{"estable desde v1.4", "Tronco v1: no lo tiene", "Entorno produccion: puesto"} {
		if !strings.Contains(out, sale) {
			t.Errorf("falta %q en %q", sale, out)
		}
	}
}
