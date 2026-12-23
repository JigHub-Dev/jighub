package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// El anuncio de un proyecto sale a quien puede verlo; quien no lo mantiene no lo publica.
func TestAnuncioDeProyecto(t *testing.T) {
	e, beto, _ := discEnv(t) // ana mantiene «equipo/jig», público; beto es de fuera
	const save, text = "/equipo/jig/ajustes/presentacion/aviso", "El viernes sale la versión nueva"

	beto.cpost(t, save, url.Values{"texto": {text}})
	if n := countRows(t, e, "SELECT count(*) FROM project_announcements"); n != 0 {
		t.Fatalf("alguien de fuera publicó el anuncio (%d)", n)
	}
	expect(t, e.cpost(t, save, url.Values{"texto": {text}, "dias": {"2"}}), http.StatusSeeOther)
	anon := &env{h: e.h, q: e.q}
	for label, who := range map[string]*env{"quien mantiene": e, "de fuera": beto, "sin sesión": anon} {
		if b := expect(t, who.get(t, "/equipo/jig/discusiones"), http.StatusOK); !strings.Contains(b, text) {
			t.Errorf("%s: no ve el anuncio", label)
		}
	}
	expect(t, e.cpost(t, save+"/quitar", url.Values{}), http.StatusSeeOther)
	if b := expect(t, anon.get(t, "/equipo/jig/discusiones"), http.StatusOK); strings.Contains(b, text) {
		t.Error("el anuncio sigue tras quitarlo")
	}
}
