package web_test

import (
	"strconv"
	"testing"
)

func TestQueCambioDebajo(t *testing.T) {
	e, toy := newEdEnv(t)
	base := strconv.Itoa(toy.tipN())
	toy.externo("ana", "cambio de debajo", "a.go", "package a\n\nvar Y = 2\n", false)

	expect(t, e.get(t, "/equipo/jig/debajo"), 200, "Desde el cambio")
	w := e.get(t, "/equipo/jig/debajo?desde="+base+"&ruta=a.go")
	expect(t, w, 200, "cambio de debajo", "ana")
	filasConEstado(t, body(w))
	expect(t, e.get(t, "/equipo/jig/debajo?desde="+base+"&ruta=nada%2F"), 200, "No entró nada")
	expect(t, e.get(t, "/equipo/jig/debajo?desde=zz"), 400, "Ese @N no vale")
	expect(t, e.get(t, "/equipo/jig/debajo?desde=999999"), 400, "todavía no existe")
	expect(t, e.get(t, "/equipo/jig/debajo?propuesta=999"), 404)
}
