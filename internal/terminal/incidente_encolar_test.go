package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «incidente encolar» pide la ruta de la cola; a un agente lo rechaza el servidor y jh lo dice.
func TestIncidenteEncolar(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/projects/o/p/incidents/3/queue":
			_, _ = w.Write([]byte(`{"issue":12,"created":true,"url":"http://x/o/p/issues/12"}`))
		case "/api/v1/projects/o/p/incidents/4/queue":
			_, _ = w.Write([]byte(`{"issue":12,"created":false}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"En la cola manda una persona"}}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	if code, out, errs := correr(dir, "incidente", "encolar", "o/p", "3"); code != salidaBien || !strings.Contains(out, "En la cola como issue #12") {
		t.Fatalf("mandar: %d %q %s", code, out, errs)
	}
	if code, out, errs := correr(dir, "incidente", "encolar", "o/p", "#4"); code != salidaBien || !strings.Contains(out, "Ya se había mandado") {
		t.Fatalf("repetir: %d %q %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "incidente", "encolar", "o/p", "3", "--tronco", "v1"); code != salidaBien {
		t.Fatalf("de un tronco de versión: %d %s", code, errs)
	}
	if got := vistas[len(vistas)-1]; got != "POST /api/v1/projects/o/p/incidents/3/queue?trunk=v1" {
		t.Errorf("tronco: %q", got)
	}
	if code, out, errs := correr(dir, "incidente", "encolar", "o/p", "5"); code == salidaBien || !strings.Contains(errs, "En la cola manda una persona") {
		t.Fatalf("rechazo: %d %q %s", code, out, errs)
	}
	if got := strings.Join(vistas, "\n"); !strings.Contains(got, "POST /api/v1/projects/o/p/incidents/3/queue") {
		t.Errorf("no se pidió la cola: %q", vistas)
	}
}
