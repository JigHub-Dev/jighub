package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Ataque: la dueña de la organización, que no administra la instalación, registra desde la web un proyecto que jig ya tiene.
func TestAtaqueRegistrarProyectoDeJigPorLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	if w := e.get(t, "/orgs/equipo/proyectos"); strings.Contains(body(w), `name="jigd"`) {
		t.Error("quien no administra la instalación no ve qué nombres de jig faltan por registrar")
	}
	e.cpost(t, "/orgs/equipo/proyectos", url.Values{"jigd": {"jig"}, "slug": {"otro"}, "visibilidad": {"private"}})
	if n := e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'otro'`); n != 0 {
		t.Fatalf("se registró: %d", n)
	}
}
