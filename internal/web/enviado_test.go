package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Lo mandado a un proyecto ajeno sale en /enviado con su turno; en el propio no.
func TestLoEnviado(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Falta una tilde"}, "body": {"En la portada."}}), http.StatusSeeOther)
	expect(t, m.other.get(t, "/enviado"), http.StatusOK, "Esperan respuesta", "Falta una tilde")
	expect(t, m.owner.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Cosa del equipo"}, "body": {"x"}}), http.StatusSeeOther)
	if body := expect(t, m.owner.get(t, "/enviado"), http.StatusOK, "Todavía nada"); strings.Contains(body, "Cosa del equipo") {
		t.Error("lo de un proyecto del que se es miembro no es «a otros»")
	}
	anon := &env{h: m.h, q: m.q}
	if w := anon.get(t, "/enviado"); w.Code == http.StatusOK {
		t.Errorf("pide cuenta: %d", w.Code)
	}
}
