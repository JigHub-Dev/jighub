package migrate

import "testing"

// Al repetir una pieza tras un corte, lo que creó el intento anterior sigue contando como nuevo.
func TestLoQueCreoUnIntentoAnteriorSigueSiendoNuevo(t *testing.T) {
	pr := &progress{before: 16, created: 24, existing: 16}
	if got := pr.summary(); got != "40 nuevos" {
		t.Errorf("%q", got)
	}
	first := &progress{created: 3, existing: 2}
	if got := first.summary(); got != "3 nuevos, 2 ya estaban" {
		t.Errorf("%q", got)
	}
}
