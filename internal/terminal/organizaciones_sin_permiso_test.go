package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Sin «org.read» no se ve ninguna organización: no se afirma que no estés en ninguna, se dice qué falta.
func TestSinOrgReadNoSeDiceQueNoEstasEnNinguna(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/user" {
			_, _ = w.Write([]byte(`{"handle":"ana","kind":"person","token":{"permissions":["user.read","project.read"]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "organizaciones")
	if code != salidaBien || !strings.Contains(out, "org.read") || strings.Contains(out, "No eres miembro") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}
