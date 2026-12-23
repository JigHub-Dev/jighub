package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Cada orden usa su ruta, de proyecto o de organización; la dirección entra por una tubería y no se imprime.
func TestWebhooks(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/orgs/ajena/"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":"not_found","message":"No existe esa organización o no tienes acceso."}}`))
		case strings.Contains(r.URL.Path, "/orgs/sinpermiso/"):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"Falta org.webhooks."}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/webhooks"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"ab-1","name":"n","url":"https://ejemplo.com/***","secret":"whsec_una_sola_vez","active":true}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deliveries/d-1"):
			_, _ = w.Write([]byte(`{"id":"d-1","state":"failed","payload":{"a":1},"response_excerpt":"mal\u001b[2J"}`))
		default:
			_, _ = w.Write([]byte(`{"data":[],"id":"d-2","state":"pending"}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden []string
		pide  string
	}{
		{[]string{"webhooks", "o/p"}, "GET /api/v1/projects/o/p/webhooks"},
		{[]string{"webhooks", "o"}, "GET /api/v1/orgs/o/webhooks"},
		{[]string{"webhook", "eventos"}, "GET /api/v1/webhook-event-types"},
		{[]string{"webhook", "probar", "o", "ab-1"}, "POST /api/v1/orgs/o/webhooks/ab-1/ping"},
		{[]string{"webhook", "entregas", "o/p", "ab-1"}, "GET /api/v1/projects/o/p/webhooks/ab-1/deliveries"},
		{[]string{"webhook", "entrega", "o/p", "ab-1", "d-1"}, "GET /api/v1/projects/o/p/webhooks/ab-1/deliveries/d-1"},
		{[]string{"webhook", "reenviar", "o", "ab-1", "d-1"}, "POST /api/v1/orgs/o/webhooks/ab-1/deliveries/d-1/redeliver"},
		{[]string{"webhook", "reenviar-fallidas", "o", "ab-1", "--simular"}, "POST /api/v1/orgs/o/webhooks/ab-1/redeliver-failed"},
		{[]string{"webhook", "entregas", "o/p", "ab-1", "--estado", "failed"}, "GET /api/v1/projects/o/p/webhooks/ab-1/deliveries?state=failed"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || strings.Contains(out, "\x1b") {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	code, out, errs := correrCon(dir, "https://ejemplo.com/ruta-secreta\n", false, "webhook", "crear", "o/p", "--nombre", "n", "--url-de", "-")
	if code != salidaBien || vista != "POST /api/v1/projects/o/p/webhooks" || !strings.Contains(cuerpo, `"url":"https://ejemplo.com/ruta-secreta"`) ||
		strings.Contains(cuerpo, "events") || !strings.Contains(out, "whsec_una_sola_vez") || strings.Contains(out+errs, "ruta-secreta") {
		t.Errorf("crear: %d %q %q %q %s", code, vista, cuerpo, out, errs)
	}
	if code, _, _ := correr(dir, "webhooks", "sinpermiso"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
	if code, _, _ := correr(dir, "webhook", "probar", "ajena", "ab-1"); code != salidaNoExiste {
		t.Errorf("de otro dueño: %d", code)
	}
	vista = ""
	for _, orden := range [][]string{{"webhook", "probar", "o", "../x"}, {"webhooks", ".."}, {"webhook", "crear", "o"}} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
