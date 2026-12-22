package web_test

import (
	"strings"
	"testing"
)

// Inicio es el README; los archivos viven en /arbol/, sin README debajo.
func TestInicioEsElReadmeYCodigoLaLista(t *testing.T) {
	e := newCodeEnv(t)
	inicio := expect(t, e.get(t, "/equipo/jig/"), 200, "Ver <a", `href="/equipo/jig/arbol/"`, "Acerca de", "Pruebas en verde")
	for _, no := range []string{`class="archivos"`, "cod-barra", "Descargar"} {
		if strings.Contains(inicio, no) {
			t.Errorf("Inicio no lleva %q", no)
		}
	}
	codigo := expect(t, e.get(t, "/equipo/jig/arbol/"), 200, `class="archivos"`, "cod-barra")
	if strings.Contains(codigo, `class="prosa"`) || strings.Contains(codigo, "Acerca de") {
		t.Error("la raíz del árbol no repite el README ni «Acerca de»")
	}
}
