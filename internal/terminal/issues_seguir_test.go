package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «issue seguir --todo» pide cada comentario.
func TestIssueSeguirTodo(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		_, _ = io.WriteString(w, `{"state":"all"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "issue", "seguir", "o/p", "3", "--todo")
	if code != salidaBien || visto != `PUT /api/v1/projects/o/p/issues/3/subscription {"state":"all"}` || !strings.Contains(out, "cada comentario") {
		t.Fatalf("%d %q %q %s", code, visto, out, errs)
	}
}
