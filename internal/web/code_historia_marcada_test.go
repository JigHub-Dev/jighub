package web_test

import "testing"

// La versión «hasta» elegida en una página se trae a la de cambios más antiguos para compararla con una de allí.
func TestHistoriaTraeLaVersionMarcada(t *testing.T) {
	e, _ := newEdEnv(t)
	b := body(e.get(t, "/equipo/jig/historia/a.go?hasta=@1&a=@2"))
	mustContain(t, "página antigua", b, `name="a" value="@2" checked`, "la que traías marcada", `name="de" value="@1" checked`)
	notContain(t, "sin repetirla", b, "hasta la de ahora")
}
