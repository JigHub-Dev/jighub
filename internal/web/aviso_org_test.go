package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// El aviso de una organización sale a sus miembros y a nadie más; quien no es dueño no lo publica.
func TestAvisoDeOrganizacionSoloParaMiembros(t *testing.T) {
	e, beto, _ := discEnv(t) // ana es dueña de «equipo», beto es de fuera
	const save, text = "/orgs/equipo/presentacion/aviso", "El viernes no se une nada"

	beto.cpost(t, save, url.Values{"texto": {text}})
	if n := countRows(t, e, "SELECT count(*) FROM org_announcements"); n != 0 {
		t.Fatalf("alguien de fuera publicó el aviso (%d)", n)
	}
	expect(t, e.cpost(t, save, url.Values{"texto": {text}, "dias": {"2"}}), http.StatusSeeOther)
	expect(t, e.get(t, "/orgs/equipo/proyectos"), http.StatusOK, text)
	anon := &env{h: e.h, q: e.q}
	for label, who := range map[string]*env{"de fuera": beto, "sin sesión": anon} {
		if b := expect(t, who.get(t, "/equipo"), http.StatusOK); strings.Contains(b, text) {
			t.Errorf("%s: ve el aviso de una organización que no es la suya", label)
		}
	}
}
