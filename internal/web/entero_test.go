package web_test

import (
	"net/http"
	"testing"
)

// El diff de un cambio dice de dónde sacar el archivo entero.
func TestDiffOfreceElArchivoEntero(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/equipo/jig/cambio/1/archivos"), http.StatusOK, `data-entero="/equipo/jig/crudo/`, "{path}")
}
