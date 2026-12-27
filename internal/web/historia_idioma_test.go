package web_test

import (
	"strings"
	"testing"
)

// Lo que jig y jighub escribieron solos se lee en el idioma de quien mira; lo de una persona, tal cual.
func TestLaHistoriaEnElIdiomaDeQuienMira(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.externo("jig", "importación inicial", "b.go", "package a\n", false)
	toy.externo("eva", "Revertir el menú porque sí", "c.go", "package a\n", false)
	toy.externo("eva", "sobraba B (revierte @2)", "d.go", "package a\n", false)
	tip := "/equipo/jig/cambio/5"

	for _, path := range []string{"/equipo/jig/tronco", tip} {
		tieneTodo(t, path+" en inglés", e.pide(t, path, "en"), "sobraba B (reverts @2)")
		tieneTodo(t, path+" en español", e.pide(t, path, "es"), "sobraba B (revierte @2)")
	}
	en := e.pide(t, "/equipo/jig/tronco", "en")
	tieneTodo(t, "tronco en inglés", en, "initial import", "Revertir el menú porque sí")
	if strings.Contains(body(en), "importación inicial") {
		t.Error("el tronco en inglés sigue diciendo «importación inicial»")
	}
}
