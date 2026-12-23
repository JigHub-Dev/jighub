package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionSalud(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":false,"channels":[],"checks":[{"key":"disco","name":"Disco","state":"mal","detail":"Ocupado al 91 %.","remedy":"Amplía el disco."}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "salud")
	if code != salidaBien || vista != "GET /api/v1/instance/health" || !strings.Contains(out, "Disco: Ocupado al 91 %.") ||
		!strings.Contains(out, "Nadie recibe los avisos") {
		t.Errorf("salud: %d %q %q %s", code, vista, out, errs)
	}
}
