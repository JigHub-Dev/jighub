package web_test

import (
	"strings"
	"testing"
)

func TestSymbolsCallsPage(t *testing.T) {
	e := newSymEnv(t)
	w := e.get(t, "/equipo/jig/simbolos/llamadas?nombre=Alfa")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("llamadas: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "quién llama", b, "Quién llama a", "Gamma", "Delta", "func Gamma() { Alfa() }", "A qué llama", "parte=1")

	// un nivel desplegado es un trozo, no otra página
	b = body(e.get(t, "/equipo/jig/simbolos/llamadas?nombre=Delta&sentido=a-que&parte=1"))
	mustContain(t, "a qué llama", b, "Alfa")
	if strings.Contains(b, "<html") {
		t.Error("parte=1 no lleva la página entera")
	}
	if w := e.get(t, "/equipo/jig/simbolos/llamadas?nombre=no%20vale"); w.Code != 400 {
		t.Errorf("un nombre que no es identificador: %d", w.Code)
	}
}
