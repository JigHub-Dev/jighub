package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

func TestSinSesionElEnvioDeHtmxContesta401(t *testing.T) {
	e := newEnv(t)
	e.cookie = nil
	w := e.post(t, "/equipo/jig/cambio/2/comentarios", url.Values{"body": {"hola"}}, map[string]string{"HX-Request": "true"})
	if w.Code != http.StatusUnauthorized || w.Header().Get("Location") != "" || w.Header().Get("X-Jighub-Aviso") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
}
