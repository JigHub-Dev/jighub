package web_test

import "testing"

func TestPesoDelCodigo(t *testing.T) {
	e, _ := newEdEnv(t)
	expect(t, e.get(t, "/equipo/jig/peso"), 200, "Archivos más grandes", "a.go", `href="/equipo/jig/archivo/a.go"`)
	expect(t, e.get(t, "/equipo/jig/peso/nada"), 200, "No hay archivos aquí")
	// El menú de la carpeta lleva a él y a los borrados.
	expect(t, e.get(t, "/equipo/jig/arbol/"), 200, `href="/equipo/jig/peso"`, `href="/equipo/jig/borrados"`)
}
