package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// resumen.json?desde=K es el resumen de lo que cambió desde la versión K, con los permisos de diff.json?desde=K.
func TestResumenDesdeUnaVersionWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	form := url.Values{"titulo": {"Funciones"}, "modo": {"archivo"}, "ruta": {"lib/a.go", "", ""}, "contenido": {"package lib\n\nfunc A() {}\n", "", ""}}
	if w := e.postForm(t, "/equipo/jig/propuestas", form); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	form = url.Values{"version": {"1"}, "modo": {"archivo"}, "ruta": {"lib/a.go", "", ""}, "contenido": {"package lib\n\nfunc A() {}\n\nfunc B() {}\n", "", ""}}
	if w := e.postForm(t, "/equipo/jig/propuestas/1/actualizar", form); w.Code != http.StatusSeeOther {
		t.Fatalf("subir otra versión: %d", w.Code)
	}
	const path = "/equipo/jig/propuestas/1/resumen.json"
	w := e.get(t, path+"?v=2&desde=1")
	b := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("desde la 1: %d %s", w.Code, b)
	}
	for _, want := range []string{`"since":1`, `"version":2`, `"what":"added"`, `"name":"B"`} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %s en %s", want, b)
		}
	}
	if strings.Contains(b, `"name":"A"`) {
		t.Errorf("A no cambió desde la versión 1: %s", b)
	}
	for _, k := range []string{"2", "0", "x"} {
		if w := e.get(t, path+"?desde="+k); w.Code != http.StatusNotFound {
			t.Errorf("desde=%s: %d", k, w.Code)
		}
	}
}
