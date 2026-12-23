package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La página de hitos de la organización: quien mantiene crea y cierra el mismo en sus proyectos; sin sesión, un proyecto
// privado no se nombra.
func TestPaginaDeHitosDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	page := "/orgs/equipo/hitos"
	expect(t, e.get(t, page), 200, "Nuevo hito en varios proyectos")
	e.post(t, page, url.Values{"accion": {"create"}, "titulo": {"entrega uno"}, "fecha": {"2099-03-02"}, "proyecto": {"jig"}}, nil)
	expect(t, e.get(t, page), 200, "entrega uno", "Cerrar en todos", "2099-03-02")
	e.post(t, page, url.Values{"accion": {"close"}, "titulo": {"entrega uno"}}, nil)
	if b := expect(t, e.get(t, page), 200); strings.Contains(b, "Cerrar en todos") {
		t.Fatal("sigue abierto tras cerrarlo en todos")
	}
	expect(t, e.get(t, page+"?estado=cerrados"), 200, "entrega uno", "Reabrir en todos")

	e.cookie = nil
	if w := e.get(t, page+"?estado=cerrados"); w.Code != http.StatusNotFound && strings.Contains(body(w), "entrega uno") {
		t.Fatal("enseña hitos de un proyecto privado")
	}
}
