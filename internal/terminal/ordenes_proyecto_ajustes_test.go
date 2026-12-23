package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Cada ajuste por su ruta; lo que no se nombra no se manda, y los marcadores se suman a los que había.
func TestProyectoAjustes(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/protected-markers"):
			_, _ = w.Write([]byte(`{"patterns":["v*","estable"]}`))
		case strings.HasSuffix(r.URL.Path, "/access"):
			_, _ = w.Write([]byte(`{"data":[{"kind":"team","handle":"nucleo","role":"maintainer"}]}`))
		case strings.HasSuffix(r.URL.Path, "/rules"):
			_, _ = w.Write([]byte(`{"organization":{"max_visibility":"internal"},"project":{},"effective":{"require_review":true,"max_token_days":7}}`))
		case strings.HasSuffix(r.URL.Path, "/freezes") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"data":[{"id":"ab-1","reason":"Cierre","active":true}]}`))
		case strings.HasSuffix(r.URL.Path, "/freezes"):
			_, _ = w.Write([]byte(`{"id":"ab-2","reason":"Cierre"}`))
		default:
			_, _ = w.Write([]byte(`{"org":"o","slug":"p","name":"P","visibility":"private","sections":{"issues":true}}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"proyecto", "acceso", "o/p"}, "GET /api/v1/projects/o/p/access", "nucleo  equipo  maintainer"},
		{[]string{"proyecto", "reglas", "o/p"}, "GET /api/v1/projects/o/p/rules", "7 días"},
		{[]string{"congelaciones", "o/p"}, "GET /api/v1/projects/o/p/freezes", "en curso"},
		{[]string{"congelacion", "quitar", "o/p", "ab-1"}, "DELETE /api/v1/projects/o/p/freezes/ab-1", "Ventana quitada."},
		{[]string{"proyecto", "marcadores-protegidos", "o/p"}, "GET /api/v1/projects/o/p/protected-markers", "estable"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	for _, c := range []struct {
		orden         []string
		pide, mandado string
	}{
		{[]string{"proyecto", "editar", "o/p", "--descripcion", "", "--wiki", "no"}, "PATCH /api/v1/projects/o/p", `{"description":"","sections":{"wiki":false}}`},
		{[]string{"congelacion", "crear", "o/p", "--hasta", "2026-12-31T09:00:00Z", "--motivo", "Cierre"}, "POST /api/v1/projects/o/p/freezes", `{"ends_at":"2026-12-31T09:00:00Z","reason":"Cierre"}`},
		{[]string{"proyecto", "marcadores-protegidos", "o/p", "--poner", "r*,v*", "--quitar", "estable"}, "PUT /api/v1/projects/o/p/protected-markers", `{"patterns":["v*","r*"]}`},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || cuerpo != c.mandado {
			t.Errorf("%v: %d %q %q %q %s", c.orden, code, vista, cuerpo, out, errs)
		}
	}
	vista = ""
	for _, orden := range [][]string{
		{"proyecto", "editar", "o/p"},
		{"proyecto", "editar", "o/p", "--wiki", "quizas"},
		{"congelacion", "crear", "o/p", "--motivo", "x"},
		{"congelacion", "crear", "o/p", "--hasta", "mañana", "--motivo", "x"},
		{"congelacion", "quitar", "o/p", "../x"},
	} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
