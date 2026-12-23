package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «jh consumo» pide la ruta que toca y dice lo que queda y cuándo se libera.
func TestConsumo(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"counts_against":"your_responsible","data":[` +
			`{"key":"issues_day","label":"Issues nuevos en 24 horas","limit":10,"used":10,"remaining":0,"frees_at":"2026-12-23T10:00:00Z"},` +
			`{"key":"storage_bytes","label":"Espacio ocupado","limit":2048,"used":1024,"remaining":1024,"unit":"bytes"}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden []string
		pide  string
	}{
		{[]string{"consumo"}, "GET /api/v1/user/consumption"},
		{[]string{"consumo", "acme/tienda"}, "GET /api/v1/projects/acme/tienda/consumption"},
		{[]string{"organizacion", "consumo", "acme"}, "GET /api/v1/orgs/acme/consumption"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
		for _, sale := range []string{"quien responde por ti", "10 de 10, no queda; vuelve a haber sitio", "1 KB de 2 KB, quedan 1 KB"} {
			if !strings.Contains(out, sale) {
				t.Errorf("%v: falta %q en:\n%s", c.orden, sale, out)
			}
		}
	}
}
