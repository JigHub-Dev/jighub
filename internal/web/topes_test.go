package web

import (
	"strings"
	"testing"
	"time"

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

// /oauth niega diciendo cuántas peticiones caben y cuánto falta.
func TestOAuthAllowDiceElTope(t *testing.T) {
	l := newLimiter(2, time.Minute)
	for i := 0; i < 2; i++ {
		if _, _, ok := l.oauthAllow("203.0.113.9"); !ok {
			t.Fatal("caben dos")
		}
	}
	over, retry, ok := l.oauthAllow("203.0.113.9")
	if ok || retry <= 0 || retry > time.Minute || !strings.Contains(over, "máximo de 2 peticiones de OAuth") {
		t.Fatalf("%v %v %q", ok, retry, over)
	}
}
