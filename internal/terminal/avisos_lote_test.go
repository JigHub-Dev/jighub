package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «aviso hecho 12,15» va en una sola petición y dice cuál falló.
func TestAvisosEnLote(t *testing.T) {
	var ruta, cuerpo string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		ruta, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Write([]byte(`{"done":[{"id":"12"}],"failed":[{"id":"15","code":"not_found","message":"No tienes ese aviso."}]}`))
	}))
	defer ts.Close()
	code, out, errs := correr(conSesion(t, ts.URL), "aviso", "hecho", "12,15")
	if code != salidaOtro || ruta != "POST /api/v1/user/notifications/bulk" || cuerpo != `{"ids":["12","15"],"state":"hecha"}` {
		t.Fatalf("%d %s %s %s", code, ruta, cuerpo, errs)
	}
	if !strings.Contains(out, "1 de 2") || !strings.Contains(out, "Falló 15") {
		t.Errorf("salida: %s", out)
	}
}
