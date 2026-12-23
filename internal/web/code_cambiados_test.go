package web_test

import "testing"

func TestLoQueMasCambia(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("ana", "toca a.go", "a.go", "package a\n\nvar Y = 2\n", false)

	expect(t, e.get(t, "/equipo/jig/mas-cambiados"), 200, `href="/equipo/jig/archivo/a.go"`, "agente")
	expect(t, e.get(t, "/equipo/jig/mas-cambiados/nada"), 200, "Nada cambió aquí en ese plazo")
	expect(t, e.get(t, "/equipo/jig/mas-cambiados?dias=0"), 400, "Esa ventana no vale")
}
