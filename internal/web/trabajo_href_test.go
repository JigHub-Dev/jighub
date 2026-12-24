package web

import "testing"

func TestEnlaceDelTrabajoDeUnaPropuesta(t *testing.T) {
	for task, want := range map[string]string{
		"Propuesta #2, versión 1":        "/equipo/jig/propuestas/2",
		"Propuesta #2, versión 1 y algo": "/equipo/jig/cambio/7",
		"":                               "/equipo/jig/cambio/7",
	} {
		if got := workHref("/equipo/jig", task, 7); got != want {
			t.Errorf("%q: %q, se esperaba %q", task, got, want)
		}
	}
}
