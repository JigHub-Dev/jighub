package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

func TestLaMananaDeQuienMantieneDesdeLaTerminal(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.URL.Path+" "+r.URL.Query().Get("q"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user/notifications":
			_, _ = io.WriteString(w, `{"data":[{"id":"12","kind":"mencion","state":"nueva","title":"ana te mencionó","body":"esto bloquea la versión"}]}`)
		case "/api/v1/user/issue-views":
			_, _ = io.WriteString(w, `{"views":[{"id":"7","name":"Sin responder","query":"is:open sin:respuesta"}]}`)
		case "/api/v1/issues":
			_, _ = io.WriteString(w, `{"data":[{"number":3,"title":"No arranca","state":"open","org":"o","project":"p","author":{"handle":"ana"}}]}`)
		case "/api/v1/projects/o/p/issues":
			_, _ = io.WriteString(w, `{"data":[],"next_cursor":"abc"}`)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, c := range []struct {
		args   []string
		quiero string
	}{
		{[]string{"avisos"}, "esto bloquea la versión"},
		{[]string{"issue", "vista", "ver", "7"}, "o/p"},
		{[]string{"triaje", "o/p"}, terminalid.Nombre + " issues o/p --buscar"},
		{[]string{"papelera", "o/p"}, terminalid.Nombre + " quitado o/p"},
		{[]string{"etiqueta", "borrar", "o/p", "bug"}, terminalid.Nombre + " quitado o/p"},
		{[]string{"hito", "borrar", "o/p", "11111111-1111-1111-1111-111111111111"}, terminalid.Nombre + " quitado o/p"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != salidaBien || !strings.Contains(out, c.quiero) {
			t.Errorf("%v: %d %q %s", c.args, code, out, errs)
		}
	}
	if !strings.Contains(strings.Join(pedido, "\n"), "/api/v1/issues is:open sin:respuesta") {
		t.Errorf("la vista no se corrió: %q", pedido)
	}
}
