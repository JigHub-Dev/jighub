package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionProbarCorreo(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":false,"results":[{"state":"MAL","name":"Correo","detail":"no contesta","remedy":"Revisa la dirección."}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "probar-correo")
	if code != salidaOtro || vista != "POST /api/v1/instance/mail-test" || !strings.Contains(out, "MAL Correo: no contesta") || !strings.Contains(out, "El correo no funciona.") {
		t.Errorf("probar-correo: %d %q %q %s", code, vista, out, errs)
	}
}
