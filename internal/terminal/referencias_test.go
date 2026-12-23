package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOrdenesDeReferencias(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"abc","prefix":"JIRA-","url_template":"https://e.example/<num>"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "referencias", "crear", "o/p", "JIRA-", "https://e.example/<num>")
	if code != salidaBien || vista != "POST /api/v1/projects/o/p/autolinks" || cuerpo == "" {
		t.Errorf("crear: %d %q %q %s %s", code, vista, cuerpo, out, errs)
	}
	if code, _, _ := correr(dir, "referencias", "borrar", "o/p", "abc"); code != salidaBien || vista != "DELETE /api/v1/projects/o/p/autolinks/abc" {
		t.Errorf("borrar: %d %q", code, vista)
	}
	vista = ""
	if code, _, _ := correr(dir, "referencias", "borrar", "o/p", "../x"); code != salidaUso || vista != "" {
		t.Errorf("id raro: %d %q", code, vista)
	}
}
