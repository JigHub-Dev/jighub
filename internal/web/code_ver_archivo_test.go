package web_test

import "testing"

// El diff de un cambio dice a la isla dónde se ve cada archivo entero.
func TestVerArchivoDesdeElDiff(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{"a.go": []byte("package a\n")})
	expect(t, e.get(t, "/equipo/jig/cambio/1/archivos"), 200, `data-ver-archivo="/equipo/jig/archivo/@1/{path}"`, `data-ver-antes="`)
}
