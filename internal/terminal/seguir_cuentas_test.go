package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSeguirDestacarYObservar(t *testing.T) {
	var pedido []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedido = append(pedido, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/user/stars" {
			_, _ = io.WriteString(w, `{"data":[{"org":"acme","slug":"web"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"handle":"robot","kind":"agent","project":"acme/web"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{
		{"cuenta", "ver", "@robot"}, {"cuenta", "seguir", "robot"}, {"cuenta", "dejar", "robot"}, {"organizacion", "seguir", "acme"},
		{"organizacion", "seguir", "acme", "--anuncios"},
		{"destacados"}, {"destacar", "acme/web"}, {"destacar", "quitar", "acme/web"}, {"observar", "acme/web", "--nivel", "todo"}, {"observar", "quitar", "acme/web"},
	} {
		if code, _, errs := correr(dir, args...); code != 0 {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
	if code, _, _ := correr(dir, "observar", "acme/web", "--nivel", "mucho"); code != salidaUso {
		t.Errorf("un nivel que no existe: %d", code)
	}
	want := []string{"GET /api/v1/users/robot", "PUT /api/v1/users/robot/follow", "DELETE /api/v1/users/robot/follow", "PUT /api/v1/orgs/acme/follow", "PUT /api/v1/orgs/acme/follow",
		"GET /api/v1/user/stars", "PUT /api/v1/projects/acme/web/star", "DELETE /api/v1/projects/acme/web/star",
		"PUT /api/v1/projects/acme/web/watch", "DELETE /api/v1/projects/acme/web/watch"}
	if strings.Join(pedido, "\n") != strings.Join(want, "\n") {
		t.Errorf("pidió:\n%s", strings.Join(pedido, "\n"))
	}
}
