package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSeguidoresYSeguidos(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/user":
			_, _ = io.WriteString(w, `{"handle":"ana"}`)
		case "/api/v1/users/ana/following":
			_, _ = io.WriteString(w, `{"data":[{"kind":"org","handle":"acme"}]}`)
		default:
			_, _ = io.WriteString(w, `{"data":[]}`)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "cuenta", "siguiendo", "yo")
	if code != 0 || !strings.Contains(out, "acme  (organización)") {
		t.Fatalf("siguiendo: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "cuenta", "seguidores", "@robot")
	if code != 0 || !strings.Contains(out, "No la sigue nadie") {
		t.Fatalf("seguidores: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "cuenta", "trabajo", "robot")
	if code != 0 || !strings.Contains(out, "No hay trabajo") {
		t.Fatalf("trabajo: %d %q %s", code, out, errs)
	}
	want := []string{"/api/v1/user", "/api/v1/users/ana/following", "/api/v1/users/robot/followers", "/api/v1/users/robot/work"}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}
