package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La cola de lo de fuera enseña lo de quien no tiene rol (no lo de quien mantiene) y lo cierra de una vez; un agente no entra.
func TestColaDeLoDeFuera(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"ruido de beto"}, "body": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, m.other.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {"charla de beto"}, "texto": {"cuerpo"}}), http.StatusSeeOther)
	expect(t, m.owner.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"tarea de ana"}, "body": {"cuerpo"}}), http.StatusSeeOther)

	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, "Lo que llega de fuera", "ruido de beto", "charla de beto", "Cerrar lo marcado")
	if page := body(m.owner.get(t, "/equipo/jig/moderacion")); strings.Contains(page, "tarea de ana") {
		t.Error("lo de quien mantiene no es de fuera")
	}

	to := "/equipo/jig/moderacion/fuera"
	pick := url.Values{"issue": {"1", "2"}, "discusion": {"1"}, "motivo": {"no-se-hara"}}
	expect(t, m.agent.cpost(t, to, pick), http.StatusForbidden)
	expect(t, m.other.cpost(t, to, pick), http.StatusForbidden)
	expect(t, m.owner.cpost(t, to, pick), http.StatusSeeOther)

	page := body(m.owner.get(t, "/equipo/jig/moderacion"))
	if strings.Contains(page, "ruido de beto") || strings.Contains(page, "charla de beto") {
		t.Error("lo cerrado sigue en la cola")
	}
	// El issue 2 es de quien mantiene: no está en la cola y sigue abierto.
	expect(t, m.owner.get(t, "/equipo/jig/issues"), 200, "tarea de ana")
}
