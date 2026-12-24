package web_test

import (
	"net/url"
	"strings"
	"testing"

	"jighub/internal/web/vistas/vbase"
)

// A quien está bloqueado en un proyecto no se le ofrece el formulario que se le rechazaría: ve el mismo aviso al mirar.
func TestBloqueadoNoVeFormularios(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"texto"}}), 303)
	form := `/equipo/jig/issues/1/comentarios"`
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, form)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "nota": {"ruido"}}), 303)
	b := expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, vbase.BlockedMessage)
	if strings.Contains(b, form) {
		t.Error("a quien está bloqueado se le sigue ofreciendo comentar")
	}
	expect(t, m.other.get(t, "/equipo/jig/issues/nuevo"), 303)
	// Quien no está bloqueado sigue viendo el formulario y ningún aviso.
	if b := expect(t, m.owner.get(t, "/equipo/jig/issues/1"), 200, form); strings.Contains(b, vbase.BlockedMessage) {
		t.Error("el aviso sale a quien no está bloqueado")
	}
}
