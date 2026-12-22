package jigd

import (
	"maps"

	"jighub/internal/scope"
)
import "slices"

// Ops son las operaciones con fila en la tabla de alcances.
func Ops() []string { return slices.Sorted(maps.Keys(opScopes)) }

// ScopeFor es el alcance que jighub pediría para op sobre project.
func ScopeFor(op, project string) (string, error) {
	want, _, err := scopeFor(op, project)
	return want, err
}

// ReadForTest deja que el cliente envíe por red una operación que jighub no usa (las de un runner), y devuelve cómo quitarla.
func ReadForTest(op string) func() {
	opScopes[op], readOnlyOps[op] = opScope{class: scope.Read}, true
	return func() { delete(opScopes, op); delete(readOnlyOps, op) }
}
