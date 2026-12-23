package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Ver, cambiar, quitar, rotar y probar plantilla: cada una por su ruta y método; solo se manda lo nombrado.
func TestWebhooksAjustes(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.Path, string(b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(r.URL.Path, "/template-preview"):
			_, _ = w.Write([]byte(`{"event":"land.created","body":"{\"x\":1}","bytes":7}`))
		case strings.HasSuffix(r.URL.Path, "/rotate-secret"):
			_, _ = w.Write([]byte(`{"id":"ab-1","name":"n","active":true,"secret":"whsec_nuevo"}`))
		default:
			_, _ = w.Write([]byte(`{"id":"ab-1","name":"n","active":true,"failures":2,"body_template":"{{.}}"}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"webhook", "ver", "o/p", "ab-1"}, "GET /api/v1/projects/o/p/webhooks/ab-1", "Fallos seguidos: 2"},
		{[]string{"webhook", "borrar", "o", "ab-1"}, "DELETE /api/v1/orgs/o/webhooks/ab-1", "Webhook quitado."},
		{[]string{"webhook", "rotar-secreto", "o/p", "ab-1"}, "POST /api/v1/projects/o/p/webhooks/ab-1/rotate-secret", "whsec_nuevo"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	code, out, errs := correr(dir, "webhook", "editar", "o/p", "ab-1", "--apagar", "--etiquetas", "")
	if code != salidaBien || vista != "PATCH /api/v1/projects/o/p/webhooks/ab-1" || cuerpo != `{"active":false,"labels":[]}` {
		t.Errorf("editar: %d %q %q %q %s", code, vista, cuerpo, out, errs)
	}
	code, out, errs = correrCon(dir, "{{.}}", false, "webhook", "plantilla", "o", "--de", "-")
	if code != salidaBien || vista != "POST /api/v1/orgs/o/webhooks/template-preview" || !strings.Contains(cuerpo, `"body_template":"{{.}}"`) || !strings.Contains(out, `{"x":1}`) {
		t.Errorf("plantilla: %d %q %q %q %s", code, vista, cuerpo, out, errs)
	}
	vista = ""
	for _, orden := range [][]string{
		{"webhook", "editar", "o/p", "ab-1"},
		{"webhook", "editar", "o/p", "ab-1", "--encender", "--apagar"},
		{"webhook", "editar", "o/p", "ab-1", "--plantilla-de", "x", "--sin-plantilla"},
		{"webhook", "plantilla", "o/p"},
		{"webhook", "borrar", "o/p", "../x"},
	} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
