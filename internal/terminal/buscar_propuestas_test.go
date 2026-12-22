package terminal

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// «propuestas --buscar» manda la búsqueda tal cual; sin --estado pide todos los estados para que el «is:» de la búsqueda mande.
func TestPropuestasBuscar(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.URL.Query().Get("q") + "|" + r.URL.Query().Get("state")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"propuestas", "o/p"}, "|"},
		{[]string{"propuestas", "o/p", "--buscar", "is:unida autor:yo"}, "is:unida autor:yo|all"},
		{[]string{"propuestas", "o/p", "--buscar", "login", "--estado", "closed"}, "login|closed"},
	} {
		if code, _, errs := correr(dir, c.args...); code != salidaBien || vista != c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, vista, errs)
		}
	}
}
