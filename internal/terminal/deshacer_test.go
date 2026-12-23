package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Lo que jh crea dice la orden que lo quita, con sus argumentos puestos.
func TestJhDiceComoDeshacer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		if strings.HasSuffix(r.URL.Path, "/comments") {
			_, _ = io.WriteString(w, `{"id":"c1","url":"u"}`)
			return
		}
		_, _ = io.WriteString(w, `{"number":7,"url":"u"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args []string
		dice string
	}{
		{[]string{"issue", "abrir", "o/p", "--titulo", "T"}, "issue cerrar o/p 7 --motivo not_planned"},
		{[]string{"issue", "comentar", "o/p", "7", "--texto", "x"}, "issue comentario borrar o/p 7 c1"},
		{[]string{"discusion", "responder", "o/p", "7", "--texto", "x"}, "discusion comentario borrar o/p 7 c1"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != salidaBien || !strings.Contains(out, "Para deshacerlo: ") || !strings.Contains(out, c.dice) {
			t.Errorf("%v: %d %s %s", c.args, code, out, errs)
		}
	}
}
