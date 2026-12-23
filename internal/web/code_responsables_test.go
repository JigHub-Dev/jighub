package web_test

import (
	"testing"

	"jighub/internal/codesearch/fakejigd"
)

// La cabecera de un archivo dice quién lo revisa según CODEOWNERS.
func TestArchivoDiceQuienLoRevisa(t *testing.T) {
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"CODEOWNERS": "docs/ @equipo/web\n", "docs/a.md": "hola\n", "main.go": "package main\n"}}}})
	mustContain(t, "con regla", body(e.get(t, "/equipo/jig/archivo/docs/a.md?modo=codigo")), "· revisa <span", "@equipo/web", "CODEOWNERS, línea 1: docs/")
	notContain(t, "sin regla", body(e.get(t, "/equipo/jig/archivo/main.go")), "· revisa <span")
}

// Viendo CODEOWNERS, quien puede arreglarlo lee qué no va a funcionar.
func TestCodeownersDiceSusProblemas(t *testing.T) {
	e := newBusqEnv(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"CODEOWNERS": "no-existe/ @nadie\n* @nadie\n"}}}})
	mustContain(t, "problemas", body(e.get(t, "/equipo/jig/archivo/CODEOWNERS")), "Esto no hará lo que parece", "@nadie no es ninguna cuenta ni equipo (línea 1, 2)",
		"no alcanza ningún archivo")
}
