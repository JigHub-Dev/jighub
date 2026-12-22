package scope_test

import (
	"testing"

	"jighub/internal/scope"
)

func TestFormas(t *testing.T) {
	if scope.All(scope.Read) != "all:read" || scope.Project("jig", scope.Land) != "project:jig:land" {
		t.Fatal("formato de los alcances")
	}
	// Los nombres que antes eran comodines o palabras reservadas son proyectos normales.
	for _, n := range []string{"jig", "all", "project", "read", "a.b-c_d", "Demo1"} {
		if !scope.ValidProject(n) {
			t.Errorf("%q es un proyecto válido", n)
		}
	}
	for _, n := range []string{"", ".oculto", "a:b", "*", "con espacio", "ñ"} {
		if scope.ValidProject(n) {
			t.Errorf("%q no es un proyecto válido en jigd", n)
		}
	}
}
