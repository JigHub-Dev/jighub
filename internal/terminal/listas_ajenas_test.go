package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestListasYDestacadosAjenos(t *testing.T) {
	var visto string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visto = r.Method + " " + r.URL.Path
		_, _ = io.WriteString(w, `{"data":[{"slug":"zzlista","name":"Mías","project":"o/zzp","projects":["o/zzp"]}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	for _, x := range []struct {
		args []string
		ruta string
	}{
		{[]string{"cuenta", "destacados", "ana"}, "GET /api/v1/users/ana/starred"},
		{[]string{"cuenta", "listas", "@ana"}, "GET /api/v1/users/ana/lists"},
		{[]string{"organizacion", "listas", "acme"}, "GET /api/v1/orgs/acme/lists"},
	} {
		code, salida, errores := correr(dir, x.args...)
		if code != salidaBien || visto != x.ruta || !strings.Contains(salida, "o/zzp") {
			t.Errorf("%v: %d %q %q %s", x.args, code, visto, salida, errores)
		}
	}
}
