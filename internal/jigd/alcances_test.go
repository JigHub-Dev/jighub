package jigd

import (
	"slices"
	"testing"

	"jighub/internal/scope"
)

// Toda operación que jighub envía tiene su fila en opScopes, con una clase que jig conoce. Una operación nueva sin fila, o una
// escritura que pida solo leer, hace fallar esto; TestRealAlcances contrasta además cada fila con un jigd de verdad.
func TestAlcanceDeCadaOperacion(t *testing.T) {
	classes := []string{scope.Read, scope.Note, scope.Land, scope.Trunk, scope.Approve, scope.Create, scope.Admin, scope.Runners}
	for _, set := range []map[string]bool{readOnlyOps, writeOps} {
		for op := range set {
			e, ok := opScopes[op]
			if !ok {
				t.Errorf("«%s» no tiene fila en opScopes (alcances.go)", op)
				continue
			}
			if !slices.Contains(classes, e.class) || e.also != "" && !slices.Contains(classes, e.also) {
				t.Errorf("«%s» pide una clase que jig no tiene: %+v", op, e)
			}
		}
	}
	for op := range writeOps {
		// project_copy lee el origen y pide además crear en todo el servidor.
		if e := opScopes[op]; e.class == scope.Read && e.also != scope.Create {
			t.Errorf("«%s» escribe y solo pide leer", op)
		}
	}
	for op := range readOnlyOps {
		// jig pide `land` para `authorship` aunque jighub solo la lea.
		if e := opScopes[op]; e.class != scope.Read && op != "authorship" {
			t.Errorf("«%s» solo lee y pide %q", op, e.class)
		}
	}
	for op, e := range opScopes {
		// Cambiar código, troncos o aprobaciones es siempre de una persona.
		if (e.class == scope.Land || e.class == scope.Trunk || e.class == scope.Approve) && e.by != byPerson {
			t.Errorf("«%s» (%s) la puede firmar el servicio", op, e.class)
		}
	}
	if _, _, err := scopeFor("borralo_todo", "a"); err == nil {
		t.Error("una operación sin fila no se envía")
	}
	if _, _, err := scopeFor("land", "a b:admin"); err == nil {
		t.Error("un nombre de proyecto raro no entra en el alcance")
	}
}
