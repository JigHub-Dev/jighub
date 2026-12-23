package web_test

import (
	"net/http"
	"testing"
)

// La lista de TODO y FIXME: se llega desde la búsqueda, y sin ninguno lo dice. Lo que busca y firma cada línea se prueba en
// internal/porhacer.
func TestPorHacerDelCodigo(t *testing.T) {
	e := newCodeEnv(t)
	expect(t, e.get(t, "/equipo/jig/buscar?modo=texto"), http.StatusOK, `href="/equipo/jig/por-hacer"`)
	expect(t, e.get(t, "/equipo/jig/por-hacer?marca=XXX"), http.StatusOK, "TODO y FIXME")
	expect(t, e.get(t, "/equipo/jig/por-hacer?en=999"), http.StatusOK, "hasta @3")
}

// Con ?tronco= la lista mira ese tronco y el formulario se queda en él.
func TestTroncoPorHacer(t *testing.T) {
	e := newTrunkEnv(t)
	expect(t, e.get(t, "/equipo/jig/por-hacer?tronco=v1"), http.StatusOK, "v1@3", `name="tronco" value="v1"`)
	expect(t, e.get(t, "/equipo/jig/por-hacer?tronco=v1&en=999"), http.StatusOK, "hasta @3")
}
