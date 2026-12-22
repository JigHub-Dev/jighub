package terminal

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// «propuesta hilo resolver» y «reabrir» escriben en la ruta del hilo; un identificador con otra forma no llega a la red.
func TestPropuestaHilo(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct{ orden, pide string }{
		{"resolver", "PUT /api/v1/projects/o/p/proposals/3/comments/ab-1/resolved"},
		{"reabrir", "DELETE /api/v1/projects/o/p/proposals/3/comments/ab-1/resolved"},
	} {
		if code, _, errs := correr(dir, "propuesta", "hilo", c.orden, "o/p", "3", "ab-1"); code != salidaBien || vista != c.pide {
			t.Errorf("%s: %d %q %s", c.orden, code, vista, errs)
		}
	}
	vista = ""
	if code, _, _ := correr(dir, "propuesta", "hilo", "resolver", "o/p", "3", "../merge"); code != salidaUso || vista != "" {
		t.Errorf("identificador raro: %d %q", code, vista)
	}
}
