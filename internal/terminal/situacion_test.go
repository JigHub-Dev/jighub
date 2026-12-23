package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModerarSituacion(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visto = r.Method + " " + r.URL.Path
		_, _ = io.WriteString(w, `{"conduct_steps":[],"url":"https://j/o/p/sancion","sanctions":[{"step":"limit","state":"active","note":"zznota","at":"2026-12-01T10:00:00Z"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, salida, errores := correr(dir, "moderar", "situacion", "o/p")
	if code != salidaBien || visto != "GET /api/v1/projects/o/p/my-standing" {
		t.Fatalf("%d %q %s", code, visto, errores)
	}
	for _, quiero := range []string{"límite  vigente", "zznota", "Apelar lo hace una persona"} {
		if !strings.Contains(salida, quiero) {
			t.Errorf("falta %q: %s", quiero, salida)
		}
	}
}
