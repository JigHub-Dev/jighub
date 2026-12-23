package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTriaje(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		vistas = append(vistas, r.URL.Path+" "+q)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(q, "sin:respuesta") {
			_, _ = io.WriteString(w, `{"data":[{"number":7,"title":"No arranca","state":"open","author":{"handle":"ana"}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "triaje", "o/p")
	if code != salidaBien || len(vistas) != 3 || !strings.Contains(out, "No arranca") || !strings.Contains(out, "Sin etiquetas:") {
		t.Errorf("triaje: %d %q %q %s", code, vistas, out, errs)
	}
	code, out, errs = correr(conSesion(t, srv.URL), "triaje", "o/p", "--json")
	if code != salidaBien || !strings.Contains(out, `"unanswered"`) || !strings.Contains(out, `"author_replied"`) {
		t.Errorf("triaje --json: %d %q %s", code, out, errs)
	}
}
