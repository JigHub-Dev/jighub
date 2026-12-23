package web_test

import (
	"testing"

	"jighub/internal/authz"
)

// En un proyecto enlazado (`jig push`) tampoco se ofrece restaurar, ni entra en el reemplazo en varios proyectos.
func TestEnlazadoNoOfreceRestaurarNiReemplazarEnLote(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true) // @3
	toy.mu.Lock()
	toy.linked = true
	toy.mu.Unlock()

	expect(t, e.get(t, "/equipo/jig/borrados"), 200, "borra a.go", authz.ReceiveOnlyPhrase)
	for _, p := range []string{"/equipo/jig/borrados", "/equipo/jig/historia/a.go"} {
		notContain(t, p, body(e.get(t, p)), "/equipo/jig/restaurar/")
	}
	notContain(t, "reemplazo en varios", body(e.get(t, "/orgs/equipo/reemplazar")), `name="p" value="jig"`)
}
