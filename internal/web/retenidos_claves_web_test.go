package web_test

import (
	"strings"
	"testing"
)

// Aprobaciones y su historial enseñan el motivo y la tarea con las claves tapadas, y el buscador no encuentra por lo tapado.
func TestAprobacionesConClavesTapadas(t *testing.T) {
	clave := "ghp_" + strings.Repeat("a1B2c3", 6) // inventada; se arma aquí para no dejarla escrita
	vivoNota.Store(" " + clave)
	t.Cleanup(func() { vivoNota.Store("") })
	e := newVivoEnv(t)
	e.login(t)
	for _, ruta := range []string{"/equipo/jig/aprobaciones", "/equipo/jig/aprobaciones/historial"} {
		got := body(e.get(t, ruta))
		if !strings.Contains(got, "cambia el cobro") || strings.Contains(got, clave) {
			t.Errorf("%s: el motivo o la tarea no salen tapados", ruta)
		}
	}
	if got := body(e.get(t, "/equipo/jig/aprobaciones/historial?q="+clave)); strings.Contains(got, `id="A3"`) {
		t.Error("el buscador encuentra por el texto tapado")
	}
}
