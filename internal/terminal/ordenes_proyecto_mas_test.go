package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Propiedades y probar una regla: ruta, método y lo mandado.
func TestProyectoMas(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/properties"):
			_, _ = w.Write([]byte(`{"properties":{"equipo":"web"},"missing":["coste"]}`))
		default:
			_, _ = w.Write([]byte(`{"total":1,"capped":false,"issues":[{"number":3,"title":"Falla"}]}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden               []string
		pide, mandado, sale string
	}{
		{[]string{"proyecto", "propiedades", "o/p"}, "GET /api/v1/projects/o/p/properties", "", "Faltan obligatorias: coste"},
		{[]string{"proyecto", "propiedades", "o/p", "--poner", "equipo=web,coste="}, "PATCH /api/v1/projects/o/p/properties", `{"properties":{"coste":"","equipo":"web"}}`, "equipo=web"},
		{[]string{"regla", "probar", "o/p", "--cuando", "parado", "--hacer", "avisar", "--dias", "30"}, "GET /api/v1/projects/o/p/automations/preview?action=notify&days=30&trigger=stale", "", "#3  Falla"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || cuerpo != c.mandado || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %q %s", c.orden, code, vista, cuerpo, out, errs)
		}
	}
	vista = ""
	for _, orden := range [][]string{
		{"proyecto", "propiedades", "o/p", "--poner", "sinigual"},
		{"regla", "probar", "o/p"},
		{"regla", "probar", "o/p", "--cuando", "cerrado", "--hacer", "archivar"},
	} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
