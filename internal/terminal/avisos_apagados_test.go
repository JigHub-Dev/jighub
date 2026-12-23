package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Lo guardado que ya no avisa se dice al listarlo.
func TestLoGuardadoQueNoAvisaSeDice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"searches":[{"id":"a1","query":"pago","off":true}]}`))
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "busquedas")
	if code != salidaBien || !strings.Contains(out, "apagada, no avisa") {
		t.Errorf("%d %q %s", code, out, errs)
	}
}
