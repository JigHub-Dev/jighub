package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Los observados y las suscripciones, cada uno por su ruta y con sus filtros.
func TestSuscripciones(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/subscriptions/projects") {
			_, _ = w.Write([]byte(`{"data":[{"project":"o/p","level":"todo"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"project":"o/p","kind":"proposal","number":"4","state":"subscribed","reason":"author","title":"Arreglo"}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"observados", "--nivel", "todo"}, "GET /api/v1/user/subscriptions/projects?level=todo", "o/p  todo"},
		{[]string{"suscripciones", "--estado", "muted", "--razon", "mention"}, "GET /api/v1/user/subscriptions?reason=mention&state=muted", "propuesta 4"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	vista = ""
	if code, _, _ := correr(dir, "observados", "--nivel", "nada"); code != salidaUso || vista != "" {
		t.Errorf("nivel raro: %d %q", code, vista)
	}
}
