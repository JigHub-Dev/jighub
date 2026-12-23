package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionCuentas(t *testing.T) {
	var vista, agente string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista, agente = r.Method+" "+r.URL.RequestURI(), r.UserAgent()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"total":1,"truncated":false,"accounts":[{"handle":"ana","kind":"person","admin":true,"totp":false,"sessions":2,"clients":[{"client":"jh","version":"303","seen_at":"2026-12-23T01:00:00Z"},{"client":"jig","seen_at":"2026-12-22T01:00:00Z"}]}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "cuentas", "--sin-segundo-paso", "--sin-actividad", "30")
	if code != salidaBien || vista != "GET /api/v1/instance/accounts?inactive_days=30&without_2fa=true" || !strings.Contains(out, "ana (person) administra=true") || !strings.Contains(out, "1 cuentas") {
		t.Errorf("cuentas: %d %q %q %s", code, vista, out, errs)
	}
	if !strings.Contains(out, "clientes=jh 303 (2026-12-23), jig sin versión (2026-12-22)") || agente != "jighub-terminal/"+Version {
		t.Errorf("versiones de cliente: %q %q", out, agente)
	}
}
