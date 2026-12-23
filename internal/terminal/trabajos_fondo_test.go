package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionTrabajos(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vistas = append(vistas, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(body)))
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"retried":2,"failed":0}`)
			return
		}
		_, _ = io.WriteString(w, `{"queues":[],"discarded":[{"id":7,"kind":"correo","attempts":3,"at":"2026-01-02T03:04:05Z"}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "trabajos", "--tipo", "correo")
	if code != salidaBien || !strings.Contains(out, "descartado 7: correo, 3 intentos") {
		t.Errorf("trabajos: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "instalacion", "reintentar-trabajos")
	if code != salidaBien || !strings.Contains(out, "en la cola: 2") {
		t.Errorf("reintentar: %d %q %s", code, out, errs)
	}
	if len(vistas) != 2 || vistas[0] != "GET /api/v1/instance/jobs?kind=correo" || vistas[1] != `POST /api/v1/instance/jobs/retry {"kind":""}` {
		t.Errorf("peticiones: %q", vistas)
	}
}
