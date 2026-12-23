package web_test

import (
	"strings"
	"testing"
)

// Donde se abre un issue se enlazan la guía, la conducta y el aviso privado de seguridad.
func TestIssueNuevoEnlazaGuiaConductaYSeguridad(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")

	// Sin archivos de comunidad no se inventa ningún enlace; el aviso privado de seguridad sale igual.
	b := expect(t, e.get(t, "/equipo/jig/issues/nuevo"), 200, `href="/equipo/jig/reportes-de-seguridad/nuevo"`, "avísalo en privado")
	if strings.Contains(b, "/equipo/jig/comunidad/guia") || strings.Contains(b, "/equipo/jig/comunidad/conducta") {
		t.Errorf("sin archivos no hay enlaces: %.400s", b)
	}

	// Otro entorno: lo leído de la raíz se recuerda un minuto.
	e = newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	e.touchPaths(t, "jig", "CONTRIBUTING.md", "CODE_OF_CONDUCT.md", "SUPPORT.md")
	expect(t, e.get(t, "/equipo/jig/issues/nuevo"), 200, `href="/equipo/jig/comunidad/guia"`, `href="/equipo/jig/comunidad/conducta"`, `href="/equipo/jig/comunidad/soporte"`)
	expect(t, e.get(t, "/equipo/jig/issues/nuevo?plantilla=-"), 200, `href="/equipo/jig/comunidad/guia"`, "Título")
}
