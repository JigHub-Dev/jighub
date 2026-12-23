package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// El espacio de un proyecto se mira y se propone: las dos órdenes solo leen.
func TestEspacioSoloLee(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/cleanup") {
			_, _ = w.Write([]byte(`{"days":60,"runs":3,"files":2,"frees_bytes":2048,"batch":500,"confirm_url":"https://j.test/o/p/ajustes/espacio?dias=60"}`))
			return
		}
		_, _ = w.Write([]byte(`{"total_bytes":7,"parts":[{"key":"code","name":"Código e historial","bytes":7}],"url":"https://j.test/o/p/ajustes/espacio"}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"espacio", "ver", "o/p"}, "GET /api/v1/projects/o/p/space", "Código e historial"},
		{[]string{"espacio", "proponer", "o/p"}, "GET /api/v1/projects/o/p/space/cleanup", "Nada se ha borrado"},
		{[]string{"espacio", "proponer", "o/p", "--dias", "60", "--solo-archivos"}, "GET /api/v1/projects/o/p/space/cleanup?days=60&files_only=true", "3 ejecuciones"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
}
