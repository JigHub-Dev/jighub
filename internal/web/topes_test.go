package web

import (
	"testing"

	"github.com/google/uuid"
)

// El tope de descargas vale para toda la instalación, además del de cada proyecto, y soltar lo devuelve.
func TestDescargasTopeTotal(t *testing.T) {
	g := descargasPuerta{maxTotal: 2}
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	if !g.entrar(a) || !g.entrar(b) {
		t.Fatal("las dos primeras deben entrar")
	}
	if g.entrar(c) {
		t.Fatal("la tercera pasa el tope total")
	}
	g.salir(c) // soltar sin haber entrado no abre hueco
	if g.entrar(c) {
		t.Fatal("el tope total no debe moverse")
	}
	g.salir(a)
	if !g.entrar(c) {
		t.Fatal("al salir una debe entrar otra")
	}
}
