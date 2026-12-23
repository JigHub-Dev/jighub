package web_test

import (
	"net/http"
	"testing"
)

// /orgs/{org}/dependencias/mapa sin relaciones lo dice; sin sesión no se enseña.
func TestPaginaDelMapaDeDependencias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const page = "/orgs/equipo/dependencias/mapa"
	expect(t, e.get(t, page), 200, "Mapa de dependencias de", "Ninguna relación")
	expect(t, e.get(t, "/orgs/nadie/dependencias/mapa"), 404)
	e.cookie = nil
	if w := e.get(t, page); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
}
