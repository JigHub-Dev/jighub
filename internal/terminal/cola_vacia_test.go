package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Un agente que mira una cola vacía sabe cómo se llena: no busca una orden para llenarla él.
func TestLaColaVacíaDiceCómoSeLlena(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_, _ = io.WriteString(w, `{"taken":false}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, args := range [][]string{{"cola", "ver", "eq/web"}, {"cola", "tomar", "eq/web"}} {
		if code, out, errs := correr(dir, args...); code != 0 || !strings.Contains(out, "cuando una persona lo pone") {
			t.Errorf("%v: %d %q %q", args, code, out, errs)
		}
	}
}

func TestUnProyectoSinOrganizaciónDiceCómoVerLos(t *testing.T) {
	code, _, errs := correr(conSesion(t, "http://127.0.0.1:1"), "cola", "ver", "web")
	if code != salidaUso || !strings.Contains(errs, "proyectos los enseña") {
		t.Fatalf("%d %q", code, errs)
	}
}
