package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// Lo de una sección apagada tampoco se ve desde otra conversación, y vuelve al encenderla.
func TestSeccionApagadaNoCita(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base, screen = "/equipo/jig", "/equipo/jig/ajustes/secciones"
	expect(t, e.cpost(t, base+"/issues", url.Values{"titulo": {"El citado"}, "body": {"texto"}}), 303)
	expect(t, e.cpost(t, base+"/discusiones", url.Values{"categoria": {"general"}, "titulo": {"Quien cita"}, "texto": {"Sobre #1 quiero hablar."}}), 303)
	const link = `href="/equipo/jig/discusiones/1"`
	expect(t, e.get(t, base+"/issues/1"), 200, link)

	expect(t, e.cpost(t, screen, url.Values{"issues": {"on"}, "wiki": {"on"}}), 303)
	if b := expect(t, e.get(t, base+"/issues/1"), 200, "El citado"); strings.Contains(b, link) {
		t.Error("con las discusiones apagadas, el issue sigue enseñando la cita")
	}

	expect(t, e.cpost(t, screen, url.Values{"issues": {"on"}, "wiki": {"on"}, "discusiones": {"on"}}), 303)
	expect(t, e.get(t, base+"/issues/1"), 200, link)
}
