package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «discusion plantilla» enseña solo el texto de la categoría pedida y, si no la tiene, dice cuáles sí; «contribuir» las nombra.
func TestOrdenPlantillaDeDiscusion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/projects/o/p/contributing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"proposals_who":"abierto","discussion_templates":[{"category":"preguntas","path":"x","body":"## Qué intentas"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args []string
		dice string
	}{
		{[]string{"discusion", "plantilla", "o/p", "preguntas"}, "## Qué intentas"},
		{[]string{"discusion", "plantilla", "o/p", "ideas"}, "Las tienen: preguntas."},
		{[]string{"contribuir", "o/p"}, "discusion plantilla o/p preguntas"},
	} {
		if code, out, errs := correr(dir, c.args...); code != salidaBien || !strings.Contains(out, c.dice) {
			t.Errorf("%v: %d %q %s", c.args, code, out, errs)
		}
	}
}
