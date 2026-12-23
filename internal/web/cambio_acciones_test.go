package web_test

import (
	"net/http"
	"testing"
)

// Con sesión, la página de un cambio de principal ofrece mirar quién usa fuera lo que toca, con la dirección del proyecto.
func TestCambioOfreceQuienLoUsaFuera(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.get(t, "/equipo/jig/cambio/1"), http.StatusOK, "Quién lo usa fuera", "proyecto=equipo%2Fjig")
}
