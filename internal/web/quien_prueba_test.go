package web_test

import (
	"strings"
	"testing"
)

// El jigd de estas pruebas tiene la verificación a mano: ninguna página puede decir que lo que entra se prueba solo.
func TestConVerificacionAManoNoSePromete(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for path, want := range map[string]string{
		"/equipo/jig/tronco":       "se prueba cuando alguien lo pide",
		"/equipo/jig/contribuir":   "no se lanzan solas",
		"/equipo/jig/verificacion": "qué se está probando",
	} {
		w := e.get(t, path)
		b := w.Body.String()
		if w.Code != 200 || !strings.Contains(b, want) {
			t.Fatalf("%s: %d, falta %q", path, w.Code, want)
		}
		for _, promesa := range []string{"después se prueba", "se prueba después", "Después el tronco se prueba"} {
			if strings.Contains(b, promesa) {
				t.Errorf("%s promete %q", path, promesa)
			}
		}
	}
}
