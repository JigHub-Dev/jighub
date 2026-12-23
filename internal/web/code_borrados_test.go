package web_test

import "testing"

func TestArchivosBorrados(t *testing.T) {
	e, toy := newEdEnv(t)
	// Sin mirar antes: el estado del tronco se guarda unos segundos y la página seguiría en @2. El caso vacío va en /borrados/src.
	toy.externo("luis", "borra a.go", "a.go", "", true) // @3

	expect(t, e.get(t, "/equipo/jig/borrados"), 200, "a.go", "borra a.go", "Ver en @2", `href="/equipo/jig/historia/a.go"`, "/equipo/jig/restaurar/a.go?de=2")
	expect(t, e.get(t, "/equipo/jig/borrados/a.go"), 200, "borra a.go")
	expect(t, e.get(t, "/equipo/jig/borrados/src"), 200, "No hay archivos borrados aquí")
	// La historia del proyecto lleva a ellos.
	expect(t, e.get(t, "/equipo/jig/historia"), 200, `href="/equipo/jig/borrados"`)
}

func TestBuscarEntreLosBorrados(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("luis", "borra a.go", "a.go", "", true)

	expect(t, e.get(t, "/equipo/jig/borrados?q=A.G"), 200, "borra a.go")
	expect(t, e.get(t, "/equipo/jig/borrados?q=zzz"), 200, "Ningún borrado coincide")
}
